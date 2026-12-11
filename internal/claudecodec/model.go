package claudecodec

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/Mapleeeeeeeeeee/cc-session-reader/internal/session"
)

var userAnswerPrefixes = []string{
	"User has answered your questions:",
	"Your questions have been answered:",
}

// harnessMarkerFields are the top-level fields Claude Code stamps on user
// entries it writes itself. They live in their own struct so ScanHeader and
// the full parse decode them from one definition.
type harnessMarkerFields struct {
	// IsMeta is not a harness marker on its own: image placeholders and
	// stop-hook feedback also carry it (ADR-009), so it only counts together
	// with another signal.
	IsMeta bool `json:"isMeta"`

	// UsageLimitNote is "wrap_up" or "release" on the notes injected around a
	// usage limit.
	UsageLimitNote string `json:"usageLimitNote"`

	Origin *rawOrigin `json:"origin"`
}

// rawOrigin is the top-level origin object. Only its kind is read.
type rawOrigin struct {
	Kind string `json:"kind"`
}

type rawEntry struct {
	harnessMarkerFields

	Type          string          `json:"type"`
	Subtype       string          `json:"subtype"`
	Timestamp     string          `json:"timestamp"`
	UUID          string          `json:"uuid"`
	DeliveryID    string          `json:"deliveryId"`
	Message       *rawMessage     `json:"message"`
	ToolUseResult json.RawMessage `json:"toolUseResult"`
	Attachment    json.RawMessage `json:"attachment"`
	Cwd           string          `json:"cwd"`

	// SourceToolUseID, together with IsMeta, identifies a harness-injected
	// user entry that is the tail of an earlier tool_use block (e.g. a skill
	// body injection following a Skill tool call), correlated by tool_use_id.
	// Not every isMeta entry is a skill injection, so the link must be
	// resolved against the preceding tool_use's name.
	SourceToolUseID string `json:"sourceToolUseID"`

	// IsAPIErrorMessage is set on the assistant entries Claude Code writes to
	// report a failed API call or a usage limit. Their model field is
	// "<synthetic>", but so is that of some real model answers, so the model
	// field cannot tell the two apart.
	IsAPIErrorMessage bool `json:"isApiErrorMessage"`

	// PromptSource is written by Claude Code (CLI >= 2.1.165) on some user
	// entries: "typed", "sdk", "system", "queued", "suggestion_accepted".
	// Absent on older transcripts and on harness injections/mid-turn relays
	// even under current CLI (ADR-009).
	PromptSource string `json:"promptSource"`

	// IsCompactSummary is the top-level field Claude Code writes on a
	// harness-injected conversation summary after a compaction. Preferred
	// over classify.go's text-based prefix match because a summary can quote
	// a harness tag (a teammate tag, <task-notification>) inside its own
	// restated content, and CLI 2.1.274 started prefixing some summaries
	// with <artifact-content-authored-by-others/>, which defeats the prefix
	// match entirely (harness drift 2026-09). Absent on transcripts that
	// never wrote the field, which leaves them to the prefix fallback.
	IsCompactSummary bool `json:"isCompactSummary"`
}

type rawMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`

	TextContent string
	Blocks      []rawContentBlock
	RawContent  string
	Usage       *rawUsage
}

type rawUsage struct {
	InputTokens              int `json:"input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreation            *struct {
		Ephemeral5mInputTokens int `json:"ephemeral_5m_input_tokens"`
		Ephemeral1hInputTokens int `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

func (m *rawMessage) UnmarshalJSON(data []byte) error {
	var aux struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
		Usage   *rawUsage       `json:"usage"`
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	m.Role = aux.Role
	m.Usage = aux.Usage
	m.decodeContent(aux.Content)
	return nil
}

func (m *rawMessage) decodeContent(content json.RawMessage) {
	m.Content = content
	if len(content) == 0 {
		return
	}
	if err := json.Unmarshal(content, &m.TextContent); err == nil {
		return
	}
	if err := json.Unmarshal(content, &m.Blocks); err == nil {
		return
	}
	m.RawContent = marshalNoEscape(content)
}

func (m rawMessage) Text() string {
	if m.TextContent != "" {
		return m.TextContent
	}
	if m.RawContent != "" {
		return m.RawContent
	}
	var parts []string
	for _, block := range m.Blocks {
		if block.Type == blockTypeText && block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func (m rawMessage) Assistant() session.AssistantMessage {
	var thinking []string
	var toolUses []session.ToolUse
	for _, block := range m.Blocks {
		switch block.Type {
		case blockTypeThinking:
			if strings.TrimSpace(block.Thinking) != "" {
				thinking = append(thinking, block.Thinking)
			}
		case blockTypeToolUse, blockTypeServerToolUse:
			input := map[string]any{}
			if len(block.Input) > 0 {
				_ = json.Unmarshal(block.Input, &input)
			}
			toolUses = append(toolUses, session.ToolUse{
				ID:    block.ID,
				Name:  block.Name,
				Input: session.ToolInput{Raw: input},
			})
		}
	}
	msg := session.AssistantMessage{
		Text:     m.Text(),
		Thinking: thinking,
		ToolUses: toolUses,
	}
	if m.Usage != nil {
		msg.Usage = &session.Usage{
			InputTokens:              m.Usage.InputTokens,
			CacheCreationInputTokens: m.Usage.CacheCreationInputTokens,
			CacheReadInputTokens:     m.Usage.CacheReadInputTokens,
			OutputTokens:             m.Usage.OutputTokens,
		}
		if cc := m.Usage.CacheCreation; cc != nil {
			msg.Usage.CacheWrite5mTokens = cc.Ephemeral5mInputTokens
			msg.Usage.CacheWrite1hTokens = cc.Ephemeral1hInputTokens
		}
	}
	return msg
}

type rawContentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Name      string          `json:"name"`
	ID        string          `json:"id"`
	ToolUseID string          `json:"tool_use_id"`
	Input     json.RawMessage `json:"input"`
	Content   json.RawMessage `json:"content"`
	// IsError is the tool_result content block's failure flag. Per ADR-003 it
	// is a one-directional signal: true always means failed, but false does not
	// mean success (real transcripts carry is_error:false on Bash results whose
	// text says "Exit code 1") — see the status ladder in toToolResult.
	IsError bool `json:"is_error"`
}

func cleanCwdPaths(text string, cwd string) string {
	if cwd == "" || text == "" {
		return text
	}
	return strings.ReplaceAll(text, cwd, ".")
}

// toToolResult builds a ToolResult from the entry's toolUseResult/tool_result
// block. toolCalls is the tool_use_id -> tool call info map accumulated by
// the caller's sequential read (nil when called from the stateless public
// ParseLine): real transcripts carry no commandName/agentType field on
// Bash/Edit/Write/Read results, so name falls back to the map, which is
// populated from the preceding assistant tool_use block's declared name.
func (e rawEntry) toToolResult(toolCalls map[string]toolCallInfo) session.ToolResult {
	var result rawToolUseResult
	if len(e.ToolUseResult) > 0 {
		_ = json.Unmarshal(e.ToolUseResult, &result)
	}
	text, toolUseID, isError := extractToolResultText(e.Message.Blocks)
	name := result.CommandName
	if name == "" {
		name = result.AgentType
	}
	if name == "" {
		name = toolCalls[toolUseID].Name
	}
	cleanText := cleanCwdPaths(text, e.Cwd)
	success := determineSuccess(result.Success, isError, cleanText)
	handbackAgentID, isHandbackNotice := result.agentHandbackLink(toolCalls[toolUseID].Name, text)
	var persistedOutputPath string
	if name == session.ToolBash {
		persistedOutputPath = result.PersistedOutputPath
	}
	return session.ToolResult{
		ToolUseID:           toolUseID,
		Success:             success,
		Text:                cleanText,
		RawName:             name,
		PersistedOutputPath: persistedOutputPath,
		HandbackAgentID:     handbackAgentID,
		IsHandbackNotice:    isHandbackNotice,
		DiffStat:            diffStatFor(name, success, result),
	}
}

type rawToolUseResult struct {
	// Success is a pointer so an absent field (the common case for Bash and
	// Read, see ADR-003) is distinguishable from an explicit false — nil means
	// "no explicit signal", not "failed".
	Success             *bool  `json:"success"`
	CommandName         string `json:"commandName"`
	AgentType           string `json:"agentType"`
	AgentID             string `json:"agentId"`
	Status              string `json:"status"`
	PersistedOutputPath string `json:"persistedOutputPath"`

	// StructuredPatch and Content feed the ADR-003 decision 3 diff summary.
	// Edit carries a non-empty StructuredPatch; Write (new file) carries an
	// empty StructuredPatch plus Content holding the file body.
	StructuredPatch []rawPatchHunk `json:"structuredPatch"`
	Content         *string        `json:"content"`
}

func (r rawToolUseResult) agentHandbackLink(toolName, text string) (agentID string, isNotice bool) {
	if toolName != session.ToolAgent || r.AgentID == "" {
		return "", false
	}
	if r.Status == "async_launched" {
		return r.AgentID, false
	}
	if r.Status != "completed" {
		return "", false
	}
	if session.HandbackNoticeAgentID(text) == r.AgentID {
		return r.AgentID, true
	}
	return "", false
}

type rawQueuedCommand struct {
	Type        string          `json:"type"`
	Prompt      json.RawMessage `json:"prompt"`
	CommandMode string          `json:"commandMode"`
	HumanTurn   bool            `json:"humanTurn"`
	SourceUUID  string          `json:"source_uuid"`
	DeliveryID  string          `json:"delivery_id"`
	Origin      struct {
		Kind               string `json:"kind"`
		From               string `json:"from"`
		Handback           bool   `json:"handback"`
		HandbackReportText string `json:"handbackReportText"`
	} `json:"origin"`
}

func decodeQueuedCommand(raw json.RawMessage) *rawQueuedCommand {
	var attachment rawQueuedCommand
	if len(raw) == 0 || json.Unmarshal(raw, &attachment) != nil || attachment.Type != "queued_command" {
		return nil
	}
	return &attachment
}

func (a rawQueuedCommand) handbackReport() *session.HandbackReport {
	origin := a.Origin
	if origin.Kind != "peer" || !origin.Handback || origin.From == "" || strings.TrimSpace(origin.HandbackReportText) == "" {
		return nil
	}
	return &session.HandbackReport{AgentID: origin.From, Text: origin.HandbackReportText}
}

func (a rawQueuedCommand) taskCompletion() *session.ToolResult {
	if a.Origin.Kind != "task-notification" {
		return nil
	}
	var prompt string
	if err := json.Unmarshal(a.Prompt, &prompt); err != nil {
		return nil
	}
	return session.ParseTaskCompletion(prompt)
}

func (a rawQueuedCommand) humanPrompt() string {
	if a.Origin.Kind != "human" || !a.HumanTurn || a.CommandMode != "prompt" {
		return ""
	}
	var message rawMessage
	message.decodeContent(a.Prompt)
	if message.RawContent != "" {
		return ""
	}
	return message.Text()
}

// rawPatchHunk is one hunk of toolUseResult.structuredPatch. Lines entries
// are prefixed "+"/"-"/" " (unified-diff convention) per ADR-003.
type rawPatchHunk struct {
	OldStart int      `json:"oldStart"`
	OldLines int      `json:"oldLines"`
	NewStart int      `json:"newStart"`
	NewLines int      `json:"newLines"`
	Lines    []string `json:"lines"`
}

// diffStatFor computes the ADR-003 decision 3 diff summary from a successful
// Edit/Write result. Returns nil when the result failed, the tool isn't
// Edit/Write, or the expected structuredPatch/content shape is missing —
// callers then fall back to the bare "-> ok" status line.
func diffStatFor(name string, success bool, result rawToolUseResult) *session.DiffStat {
	if !success {
		return nil
	}
	switch name {
	case session.ToolEdit:
		if len(result.StructuredPatch) == 0 {
			return nil
		}
		var additions, deletions int
		for _, hunk := range result.StructuredPatch {
			for _, line := range hunk.Lines {
				switch {
				case strings.HasPrefix(line, "+"):
					additions++
				case strings.HasPrefix(line, "-"):
					deletions++
				}
			}
		}
		return &session.DiffStat{
			Additions:    additions,
			Deletions:    deletions,
			NewStartLine: result.StructuredPatch[0].NewStart,
			HunkCount:    len(result.StructuredPatch),
		}
	case session.ToolWrite:
		if len(result.StructuredPatch) != 0 || result.Content == nil {
			return nil
		}
		return &session.DiffStat{
			IsNewFile:    true,
			NewFileLines: countContentLines(*result.Content),
		}
	default:
		return nil
	}
}

// countContentLines counts the visible lines of Write's new-file content. A
// trailing newline (the common text-file convention) does not count as an
// extra blank line, so "a\nb\n" and "a\nb" both report 2 lines.
func countContentLines(content string) int {
	if content == "" {
		return 0
	}
	lines := strings.Split(content, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return len(lines)
}

// nonZeroExitCodeLine matches the bare "Exit code N" line Claude Code puts at
// the top of a failed Bash result. N must be checked: "Exit code 0" is a
// success marker, not a failure signature.
var nonZeroExitCodeLine = regexp.MustCompile(`^Exit code (\d+)\s*$`)

// hookErrorSignature matches the first line of a PreToolUse/PostToolUse hook
// rejection, which Claude Code renders as ordinary result content rather than
// setting is_error. Two shapes are seen: "PreToolUse:Bash hook error: ..." and
// the older "PreToolUse:Bash [<command>] hook error: ...".
var hookErrorSignature = regexp.MustCompile(`^(?:Pre|Post)ToolUse(?::\S+)?(?: \[.*\])? hook error`)

// determineSuccess applies the ADR-003 status ladder: the first applicable
// signal wins. explicitSuccess is nil when toolUseResult.success was absent
// from the transcript line (the common case for Bash/Read).
func determineSuccess(explicitSuccess *bool, isError bool, text string) bool {
	if explicitSuccess != nil {
		return *explicitSuccess
	}
	if isError {
		return false
	}
	if hasKnownFailureSignature(text) {
		return false
	}
	return true
}

// hasKnownFailureSignature sniffs the first line of the result text for the
// small, enumerated set of known-failure patterns from ADR-003. This is
// deliberately not a general heuristic: a false FAILED misleads the reader as
// badly as a false ok, so new signatures are added only with a real transcript
// sample as evidence.
//
// Only the first line is read because both signatures open the result. A
// signature further down is the body of a successful result that happens to
// quote one, such as a paged `cc-session inherit` output of a session that
// hit a hook error.
func hasKnownFailureSignature(text string) bool {
	firstLine, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if match := nonZeroExitCodeLine.FindStringSubmatch(firstLine); match != nil && match[1] != "0" {
		return true
	}
	return hookErrorSignature.MatchString(firstLine)
}

func extractToolResultText(blocks []rawContentBlock) (string, string, bool) {
	for _, block := range blocks {
		if block.Type != blockTypeToolResult {
			continue
		}
		if len(block.Content) == 0 {
			return "", block.ToolUseID, block.IsError
		}
		var s string
		if err := json.Unmarshal(block.Content, &s); err == nil {
			return s, block.ToolUseID, block.IsError
		}
		var subBlocks []rawContentBlock
		if err := json.Unmarshal(block.Content, &subBlocks); err == nil {
			var parts []string
			for _, subBlock := range subBlocks {
				if subBlock.Type == blockTypeText && subBlock.Text != "" {
					parts = append(parts, subBlock.Text)
				}
			}
			return strings.Join(parts, "\n"), block.ToolUseID, block.IsError
		}
		return string(block.Content), block.ToolUseID, block.IsError
	}
	return "", "", false
}

func extractUserAnswer(blocks []rawContentBlock) string {
	text, _, _ := extractToolResultText(blocks)
	for _, prefix := range userAnswerPrefixes {
		if strings.HasPrefix(text, prefix) {
			return text
		}
	}
	return ""
}

func (e rawEntry) extractAllText() string {
	var parts []string
	if e.Message != nil {
		if text := e.Message.Text(); text != "" {
			parts = append(parts, text)
		}
		for _, block := range e.Message.Blocks {
			switch block.Type {
			case blockTypeToolUse:
				if len(block.Input) > 0 {
					parts = append(parts, marshalNoEscape(block.Input))
				}
			case blockTypeToolResult:
				text, _, _ := extractToolResultText([]rawContentBlock{block})
				if text != "" {
					parts = append(parts, text)
				}
			case blockTypeThinking:
				if block.Thinking != "" {
					parts = append(parts, block.Thinking)
				}
			}
		}
	}

	var tr map[string]any
	if len(e.ToolUseResult) > 0 && json.Unmarshal(e.ToolUseResult, &tr) == nil {
		// stdout/stderr/output are CLI results; content covers file-based tool outputs.
		for _, key := range []string{"stdout", "stderr", "output", "content"} {
			if v, ok := tr[key]; ok && v != nil {
				parts = append(parts, fmt.Sprintf("%v", v))
			}
		}
	}
	return strings.Join(parts, "\n")
}

func marshalNoEscape(raw json.RawMessage) string {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return string(raw)
	}
	return session.MarshalNoEscape(v)
}
