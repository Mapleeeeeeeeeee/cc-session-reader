// Package claudecodec converts Claude Code transcript JSONL into session events.
package claudecodec

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/Mapleeeeeeeeeee/cc-session-reader/internal/session"
)

// noiseTypes are entry types that carry no user/assistant conversation content
// and are filtered out during session parsing. These include metadata entries
// (ai-title, custom-title, agent-name, mode, permission-mode), infrastructure
// signals (bridge-session, queue-operation, progress, system), and large
// payloads irrelevant to conversation flow (file-history-snapshot, attachment).
var noiseTypes = map[string]bool{
	"file-history-snapshot": true,
	"attachment":            true,
	"bridge-session":        true,
	"last-prompt":           true,
	"permission-mode":       true,
	"mode":                  true,
	"ai-title":              true,
	"custom-title":          true,
	"agent-name":            true,
	"pr-link":               true,
	"queue-operation":       true,
	"progress":              true,
	"system":                true,

	// Added by Claude Code after the original list; observed in 120
	// transcripts from the 60 days before 2026-08-30 (2,976 entries, 597 KB).
	// Listing them changes no output: they carry no "message" field, so
	// parseLine drops them either way. It changes accounting, because an
	// unlisted type falls through unparsed instead of becoming EventNoise,
	// leaving its bytes out of the analyzer's system_noise bucket.
	"atis-latch":                true,
	"frame-link":                true,
	"worktree-state":            true,
	"file-history-delta":        true,
	"artifact-autoreact-ledger": true,
	"artifact-comment-monitor":  true,
	"agent-setting":             true,
	"cost-state":                true,

	// Added after the ADR-008 scan was extended to the subagent transcript
	// layer; observed 600 entries / 82 KB in the same 60-day window.
	"relocated": true,

	// Added by the harness drift 2026-09 scan, the same gap as the ADR-008
	// §1 list above: a fork's parent-context marker in a subagent
	// transcript, no "message" field, so it fell through unparsed instead
	// of becoming EventNoise.
	"fork-context-ref": true,
}

// conversationTypes are the only entry types that can be conversation. Any
// other type is dropped even when it carries message.role, because Claude
// Code keeps adding message-bearing records that are not conversation (since
// 2.1.300, api-request-blob holds a copy of the API request content, which
// would print every message a second time). Do not list such a type in
// noiseTypes either: noise counts toward the raw side of stats, and a copy
// of content already in the transcript would inflate the savings ratio.
var conversationTypes = map[string]bool{
	"user":      true,
	"assistant": true,
}

// knownNonConversationTypes are dropped types seen in real transcripts that
// are request copies or metadata. `audit` reports every other dropped type as
// unknown, and flags one that carries message.role as possibly a new
// conversation type. Seen since CLI 2.1.300 (2026-10-16); only
// api-request-blob carries a message.
var knownNonConversationTypes = map[string]bool{
	"api-request-blob":  true,
	"api-request":       true,
	"api-request-shape": true,
	"session-owner":     true,
	"tools-used":        true,
}

func ReadFile(path string, handle func(session.Event) error) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open transcript: %w", err)
	}
	defer f.Close()

	toolCalls := map[string]toolCallInfo{}
	queuedMessages := queuedUserMessages{}
	reader := bufio.NewReader(f)
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) == 0 && readErr == io.EOF {
			break
		}
		if readErr != nil && readErr != io.EOF {
			return fmt.Errorf("read transcript: %w", readErr)
		}
		if len(bytes.TrimSpace(line)) == 0 {
			if readErr == io.EOF {
				break
			}
			continue
		}
		event, ok, parseErr := parseTranscriptLine(line, toolCalls, queuedMessages)
		if parseErr != nil {
			return parseErr
		}
		if ok {
			if err := handle(event); err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			break
		}
	}
	return nil
}

func ReadAll(path string) ([]session.Event, error) {
	var events []session.Event
	err := ReadFile(path, func(event session.Event) error {
		events = append(events, event)
		return nil
	})
	return events, err
}

// ParseLine returns no event for a record the reader drops, including a
// discarded record: those events exist only for ReadFile's callers.
func ParseLine(line []byte) (session.Event, bool, error) {
	event, ok, err := parseTranscriptLine(line, nil, nil)
	if event.Kind == session.EventDiscardedRecord {
		return session.Event{}, false, err
	}
	return event, ok, err
}

// toolCallInfo is the per-tool_use state ReadFile threads across the
// sequential read, correlated to later entries by tool_use_id: the tool's
// name (for tool_result RawName resolution, see toToolResult) and, for a
// Skill invocation, the skill/args from its input (for classifying the
// isMeta entry that injects the skill body, see classifySkillInjectionByLink).
type toolCallInfo struct {
	Name      string
	Skill     string
	SkillArgs string
}

// parseTranscriptLine is ParseLine's implementation, extended with the
// tool_use_id -> tool call info state ReadFile accumulates across a
// sequential read. Real transcripts carry no commandName/agentType field on
// Bash/Edit/Write/Read toolUseResults — the tool name only exists on the
// preceding assistant tool_use block, correlated by tool_use_id — so a
// tool_result's name/DiffStat can only be resolved with that cross-line
// state. The same correlation resolves a skill-body injection that carries
// no "Base directory for this skill:" line (see classifySkillInjectionByLink).
// ParseLine keeps its public, stateless single-line contract by passing
// toolCalls=nil, under which both fall back to their text-based paths only,
// same as before this fix.
func parseTranscriptLine(line []byte, toolCalls map[string]toolCallInfo, queuedMessages queuedUserMessages) (session.Event, bool, error) {
	var raw rawEntry
	if err := json.Unmarshal(line, &raw); err != nil {
		return session.Event{}, false, fmt.Errorf("parse transcript line: %w", err)
	}
	event := session.Event{
		Timestamp: raw.Timestamp,
		RawType:   raw.Type,
	}

	if raw.Type == recordTypeSystem && raw.Subtype == systemSubtypeCompaction {
		event.Kind = session.EventCompactBoundary
		return event, true, nil
	}

	if noiseTypes[raw.Type] {
		var queued *rawQueuedCommand
		if raw.Type == "attachment" {
			queued = decodeQueuedCommand(raw.Attachment)
		}
		if queued != nil {
			if prompt := queued.humanPrompt(); strings.TrimSpace(prompt) != "" {
				if queuedMessages.record(true, raw.UUID, queued.SourceUUID, queued.DeliveryID) {
					return session.Event{}, false, nil
				}
				event.Kind = session.EventUserMessage
				event.User = &session.UserMessage{Text: prompt, PromptSource: session.PromptSourceQueued}
				return event, true, nil
			}
		}
		event.Kind = session.EventNoise
		event.Noise = &session.NoiseEvent{Text: raw.extractAllText()}
		if queued != nil {
			event.Noise.HandbackReport = queued.handbackReport()
			event.TaskCompletion = queued.taskCompletion()
		}
		return event, true, nil
	}

	if !conversationTypes[raw.Type] {
		return session.Event{
			Kind:    session.EventDiscardedRecord,
			RawType: raw.Type,
			Discarded: &session.DiscardedRecord{
				Chars:          utf8.RuneCount(bytes.TrimSpace(line)),
				HasMessageRole: raw.Message != nil && raw.Message.Role != "",
				IsKnown:        knownNonConversationTypes[raw.Type],
			},
		}, true, nil
	}

	if raw.Message == nil {
		return session.Event{}, false, nil
	}

	if len(raw.ToolUseResult) > 0 {
		toolResult := raw.toToolResult(toolCalls)
		event.Kind = session.EventToolResult
		event.Tool = &toolResult
		if answer := extractUserAnswer(raw.Message.Blocks, toolResult.RawName, raw.ToolUseResult); answer != "" {
			event.User = &session.UserMessage{Text: answer, IsAnswer: true}
		}
		return event, true, nil
	}

	switch raw.Message.Role {
	case "user":
		text := raw.Message.Text()
		if strings.TrimSpace(text) == "" {
			return session.Event{}, false, nil
		}
		event.Kind = session.EventUserMessage
		if classified := classifyCompactionSummaryByField(text, raw.IsCompactSummary); classified != nil {
			event.User = classified
		} else if classified := classifyContinuePrompt(text, raw.IsMeta); classified != nil {
			event.User = classified
		} else if classified := classifyInjectedUserMessage(text, raw.harnessMarkerFields); classified != nil {
			event.User = classified
		} else if classified := classifySkillInjectionByLink(text, raw.IsMeta, raw.SourceToolUseID, toolCalls); classified != nil {
			event.User = classified
		} else if classified := classifyCommandUserMessage(text); classified != nil {
			event.User = classified
		} else if classified := classifyHarnessUserMessage(text); classified != nil {
			event.User = classified
		} else {
			event.User = &session.UserMessage{Text: text}
		}
		event.User.PromptSource = raw.PromptSource
		// ADR-009 decision 4: a human promptSource overrules a harness verdict
		// from the text classifiers above (0 observed conflicts, but the rule
		// is pinned so a future rewording can't quietly flip the label). The
		// message reverts to a plain user message under its original text.
		if session.IsHumanPromptSource(raw.PromptSource) && event.User.IsClassifiedAsHarness() {
			event.User = &session.UserMessage{Text: text, PromptSource: raw.PromptSource}
		}
		if event.User.IsTaskNotification {
			event.TaskCompletion = session.ParseTaskCompletion(text)
		}
		if !event.User.IsClassifiedAsHarness() && raw.PromptSource != session.PromptSourceSystem && queuedMessages.record(false, raw.UUID, raw.DeliveryID) {
			return session.Event{}, false, nil
		}
		return event, true, nil
	case "assistant":
		if block, ok := raw.Message.advisorToolResultBlock(); ok {
			toolResult := block.toAdvisorToolResult()
			event.Kind = session.EventToolResult
			event.Tool = &toolResult
			return event, true, nil
		}
		assistant := raw.Message.Assistant()
		assistant.IsAPIError = raw.IsAPIErrorMessage
		if strings.TrimSpace(assistant.Text) == "" && len(assistant.ToolUses) == 0 && len(assistant.Thinking) == 0 {
			return session.Event{}, false, nil
		}
		for i := range assistant.ToolUses {
			assistant.ToolUses[i].Cwd = raw.Cwd
		}
		if toolCalls != nil {
			for _, toolUse := range assistant.ToolUses {
				info := toolCallInfo{Name: toolUse.Name}
				if toolUse.Name == session.ToolSkill {
					info.Skill = toolUse.Input.String("skill")
					info.SkillArgs = toolUse.Input.String("args")
				}
				toolCalls[toolUse.ID] = info
			}
		}
		event.Kind = session.EventAssistantMessage
		event.Assistant = &assistant
		return event, true, nil
	default:
		return session.Event{}, false, nil
	}
}

// queuedUserMessages tracks whether a message ID was seen on a queued attachment.
type queuedUserMessages map[string]bool

// record returns true when these IDs identify an already rendered queued message.
func (messages queuedUserMessages) record(isQueued bool, ids ...string) bool {
	if messages == nil {
		return false
	}
	isDuplicate := false
	// A record may use the same ID for more than one field.
	for _, id := range ids {
		if wasQueued, seen := messages[id]; seen && (isQueued || wasQueued) {
			isDuplicate = true
		}
	}
	for _, id := range ids {
		if id != "" {
			messages[id] = isQueued || messages[id]
		}
	}
	return isDuplicate
}

// Codec implements session.TranscriptReader for Claude Code JSONL transcripts.
type Codec struct{}

func (Codec) ReadAll(path string) ([]session.Event, error) {
	return ReadAll(path)
}

// headerScanCandidateBudget bounds how many genuine (non-noise) user-authored
// lines ScanHeader inspects before giving up on finding a real prompt.
// Known-noise shapes — command invocations/output, skill injections, tool
// results, empty text — don't consume this budget: a session that opens with
// a long run of harness noise before the first real question must not
// exhaust the budget on noise alone (see classifyCommandUserMessage /
// classifyHarnessUserMessage below for what counts as noise).
const headerScanCandidateBudget = 20

// headerScanMaxPhysicalLines hard-caps the raw lines ScanHeader reads,
// independent of headerScanCandidateBudget. Because noise no longer consumes
// the candidate budget, a session with no real user message at all (e.g. a
// fully automated inherit chain) needs this separate bound so the scan still
// terminates instead of reading toward EOF.
const headerScanMaxPhysicalLines = 200

// commandPreviewMaxRunes caps the synthesized command-fallback preview (see
// commandFallbackPreview) at the same width as the bang-command marker.
const commandPreviewMaxRunes = 80

// requestInterruptedPrefix marks the fixed harness sentinel Claude Code
// inserts as a user-role text block when a tool call is interrupted (seen as
// both "[Request interrupted by user]" and "[Request interrupted by user for
// tool use]" across real transcripts). It is structurally indistinguishable
// from a real question — same shape, same role — but it is never something
// the human typed, so ScanHeader must not pick it as the list preview ahead
// of an actual question or the command-fallback marker.
const requestInterruptedPrefix = "[Request interrupted by user"

// headerLine is the minimal shape ScanHeader needs from a transcript line.
// Message reuses rawMessage so command/skill-injection classification (and
// its text normalization across string vs. block-array content) stays a
// single source of truth shared with the full parse path in classify.go.
type headerLine struct {
	harnessMarkerFields

	Type      string      `json:"type"`
	Timestamp string      `json:"timestamp"`
	Message   *rawMessage `json:"message"`
}

// ScanHeader reads a bounded prefix of a JSONL transcript and returns its
// first timestamp, its last timestamp (from a bounded tail read — see
// readLastTimestamp — not a full scan), and the first real user prompt
// found. Implements session.HeaderScanner.
//
// Known-noise user-role lines (command invocations/output, skill injections,
// tool results, empty text, interrupted-request sentinels) are skipped
// without consuming the scan budget. If no real prompt turns up within that
// budget, FirstUserPrompt falls back
// to a one-line preview of the first command invocation seen, e.g.
// "[/cc-session inherit 9cd01951]" — enough to identify the session in an
// inherit chain even when the real question lies far beyond the scan window.
func (Codec) ScanHeader(path string) (*session.HeaderInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	info := &session.HeaderInfo{}
	var commandFallback string
	candidateBudget := headerScanCandidateBudget

	scanner := bufio.NewScanner(f)
	physicalLines := 0
	for scanner.Scan() && physicalLines < headerScanMaxPhysicalLines {
		physicalLines++
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		var h headerLine
		if err := json.Unmarshal(line, &h); err != nil {
			continue
		}

		if info.Timestamp == "" && h.Timestamp != "" {
			info.Timestamp = h.Timestamp
		}

		if h.Type != "user" || h.Message == nil || h.Message.Role != "user" {
			continue
		}

		text := h.Message.Text()

		if classified := classifyCommandUserMessage(text); classified != nil {
			captureCommandFallback(&commandFallback, text)
			continue
		}
		if classified := classifyHarnessUserMessage(text); classified != nil {
			captureCommandFallback(&commandFallback, text)
			continue
		}
		if classifyInjectedUserMessage(text, h.harnessMarkerFields) != nil {
			continue
		}
		trimmed := strings.TrimSpace(text)
		if trimmed == "" || strings.HasPrefix(trimmed, requestInterruptedPrefix) {
			continue
		}

		if info.FirstUserPrompt == "" {
			info.FirstUserPrompt = text
		}
		candidateBudget--
		if candidateBudget <= 0 || (info.Timestamp != "" && info.FirstUserPrompt != "") {
			break
		}
	}

	if info.FirstUserPrompt == "" && commandFallback != "" {
		info.FirstUserPrompt = commandFallback
	}

	if ts, err := readLastTimestamp(f); err == nil && ts != "" {
		info.EndTimestamp = ts
	}

	return info, nil
}

// captureCommandFallback records the first command invocation's one-line
// preview into *fallback. It is a no-op once a preview has already been
// captured, and for lines that carry no <command-name> tag at all (e.g.
// skill injections, which reach this call too since both known-noise
// branches in ScanHeader route through it).
func captureCommandFallback(fallback *string, text string) {
	if *fallback != "" {
		return
	}
	if preview := commandFallbackPreview(text); preview != "" {
		*fallback = preview
	}
}

// commandFallbackPreview extracts the <command-name>/<command-args> pair from
// a command invocation entry and renders it as a compact marker, e.g.
// "[/cc-session inherit 9cd01951]". Returns "" when text carries no
// <command-name> tag (the caller then leaves the fallback unset).
func commandFallbackPreview(text string) string {
	name := strings.TrimSpace(extractBetween(text, tagCommandNameOpen, tagCommandNameClose))
	if name == "" {
		return ""
	}
	marker := name
	if args := strings.TrimSpace(extractBetween(text, tagCommandArgsOpen, tagCommandArgsClose)); args != "" {
		marker += " " + shortenCommandArgs(args)
	}
	return "[" + session.Truncate(marker, commandPreviewMaxRunes) + "]"
}

// shortenCommandArgs truncates each whitespace-separated argument token to
// session.ShortID's 8-rune convention, so a UUID session-ID argument reads as
// its identifying prefix instead of the full 36-character value.
func shortenCommandArgs(args string) string {
	fields := strings.Fields(args)
	for i, field := range fields {
		fields[i] = session.ShortID(field, 8)
	}
	return strings.Join(fields, " ")
}
