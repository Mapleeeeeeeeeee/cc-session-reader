// Package session defines the normalized domain model used by the reader.
package session

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// ansiEscapePattern matches ANSI/VT100 escape sequences: an ESC (\x1b)
// followed by a CSI sequence "[ ... <final-byte>" (covers SGR colour codes
// like "\x1b[38;2;136;136;136m" and "\x1b[1m"/"\x1b[22m"/"\x1b[39m"), or a
// single two-character escape. Content characters such as the "⛁ ⛶" box
// glyphs are not escape codes and are left untouched.
var ansiEscapePattern = regexp.MustCompile(`\x1b(?:\[[0-9;?]*[ -/]*[@-~]|[@-Z\\-_])`)

// StripANSI removes terminal control sequences from s, leaving printable
// content intact. Used when rendering command output bodies in verbose mode.
func StripANSI(s string) string {
	return ansiEscapePattern.ReplaceAllString(s, "")
}

type EventKind string

const (
	EventUserMessage      EventKind = "user_message"
	EventAssistantMessage EventKind = "assistant_message"
	EventToolResult       EventKind = "tool_result"
	EventNoise            EventKind = "noise"
	EventDiscardedRecord  EventKind = "discarded_record"
	EventCompactBoundary  EventKind = "compact_boundary"
)

// Tool names. Single source of truth for tool name literals shared across the
// summarizer, formatter, and claudecodec packages.
const (
	ToolBash            = "Bash"
	ToolRead            = "Read"
	ToolEdit            = "Edit"
	ToolWrite           = "Write"
	ToolAgent           = "Agent"
	ToolGrep            = "Grep"
	ToolGlob            = "Glob"
	ToolSkill           = "Skill"
	ToolAskUserQuestion = "AskUserQuestion"
	ToolSearch          = "ToolSearch"
	ToolAdvisor         = "advisor"
)

type Event struct {
	Kind      EventKind
	Timestamp string
	RawType   string

	User      *UserMessage
	Assistant *AssistantMessage
	Tool      *ToolResult
	Noise     *NoiseEvent
	Discarded *DiscardedRecord

	// TaskCompletion is the result reported separately from the tool's launch response.
	TaskCompletion *ToolResult
}

type UserMessage struct {
	Text     string
	IsAnswer bool

	// CommandMarker is the one-line representation of a slash- or bang-command
	// invocation, e.g. "[/context]" or "[!ls -la]". Empty for plain user
	// messages and for command output. When set, formatters render the marker
	// instead of Text regardless of verbosity.
	CommandMarker string

	// IsCommandNoise marks machine-generated command output that Claude Code
	// stores as a user-role entry (<local-command-stdout>, <bash-stdout>,
	// <bash-stderr>, <local-command-caveat>). The body is dropped by default
	// and only shown under -verbose-commands.
	IsCommandNoise bool

	// IsCaveat marks the boilerplate <local-command-caveat> disclaimer. It is
	// dropped unconditionally (zero information even in verbose mode).
	IsCaveat bool

	// IsSkillInjection marks a user message that injects a SKILL.md body.
	// The SkillName field carries the extracted skill name for compact rendering.
	IsSkillInjection bool
	SkillName        string
	SkillArgs        string

	// IsTeammateMessage marks a teammate-message with harness warning boilerplate.
	IsTeammateMessage bool

	// IsCoordinatorMessage marks a "The coordinator sent a message while you
	// were working:" notice in a subagent transcript. Like a teammate
	// message, it starts a round of work rather than describing one already
	// underway.
	IsCoordinatorMessage bool

	// IsCommandInjection marks a <command-message>/<command-name> XML block
	// that precedes a skill injection (distinct from the existing CommandMarker
	// which covers slash-commands detected via <command-name> at line start).
	IsCommandInjection bool

	// IsContextUsage marks a /context output block (runtime token table).
	IsContextUsage bool

	// IsSystemReminder marks a <system-reminder> harness injection.
	IsSystemReminder bool

	// IsTaskNotification marks a <task-notification> background-task report.
	IsTaskNotification bool

	// IsCompactionSummary marks the harness-authored conversation summary
	// injected when a session continues past a context compaction.
	IsCompactionSummary bool

	// IsInterrupted marks the "[Request interrupted by user]" sentinel.
	IsInterrupted bool

	// IsAgentsStopped marks the "N background agents were stopped" notice.
	IsAgentsStopped   bool
	StoppedAgentCount int

	// IsStopHookGoal marks the session-scoped Stop hook activation notice.
	// GoalCondition is the goal text, the only part of the ~490-character
	// notice that is not fixed boilerplate.
	IsStopHookGoal bool
	GoalCondition  string

	// IsContinuePrompt marks the exact-text "Continue from where you left
	// off." isMeta message. It is the tail of an invocation already started
	// elsewhere, the same reasoning as the Stop hook notice.
	IsContinuePrompt bool

	// IsForkBoilerplate marks the harness preamble sent to a worker fork
	// ("<fork-boilerplate>...</fork-boilerplate>"), possibly followed by the
	// fork's actual directive after the closing tag.
	IsForkBoilerplate bool

	// IsNoVisibleOutputNudge marks the fixed harness nudge sent when the
	// previous assistant turn produced no visible output.
	IsNoVisibleOutputNudge bool

	// IsMidTurnUserMessage marks a message the user typed while the agent
	// was still working on the previous turn. Unlike the other harness
	// subtypes above, the body is genuinely human-typed — the harness only
	// wraps it in an explanation of when it arrives — so it renders under
	// the user role. MidTurnUserText is that body with the wrapper stripped.
	IsMidTurnUserMessage bool
	MidTurnUserText      string

	// IsWorkflowUserRequest marks the workflow harness's frame relaying the
	// user request that triggered a workflow run: the first entry of every
	// subagent workflow transcript, and per the frame's own wording "the
	// only user voice in this task."
	IsWorkflowUserRequest bool

	// IsWorkflowComputedTask marks the workflow harness's frame that follows
	// IsWorkflowUserRequest: the task text a workflow script computed at
	// runtime, which actually starts the subagent's work.
	IsWorkflowComputedTask bool

	// IsHandbackNudge marks the harness's reminder that a subagent's report
	// was never delivered via SubagentHandback.
	IsHandbackNudge bool

	// IsStructuredOutputNudge marks the harness's reminder that the
	// StructuredOutput tool must be called before stopping.
	IsStructuredOutputNudge bool

	// IsCutOffResumeNudge marks the harness's instruction to resume a
	// response that was cut off mid-stream.
	IsCutOffResumeNudge bool

	// IsStopHookFeedback marks a Stop hook's condition-evaluation report,
	// sent after a turn to say whether the hook's goal was met. Distinct
	// from IsStopHookGoal, which marks the hook's one-time activation
	// notice.
	IsStopHookFeedback bool

	// IsInvocationNotice marks the isMeta text Claude Code writes after a
	// slash command that launches a published Artifact type ("`/design` was
	// invoked: ..."). InvokedCommand is the command with its slash. The
	// command's own arguments already appear in the command injection entry
	// before it.
	IsInvocationNotice bool
	InvokedCommand     string

	// UsageLimitNote is the value of the top-level "usageLimitNote" field
	// Claude Code writes on the notes it injects around a usage limit:
	// "wrap_up" when the limit is reached, "release" when it no longer
	// applies. Empty on every other message.
	UsageLimitNote string

	// IsAutoContinuation marks an entry whose origin.kind is
	// "auto-continuation": the prompt Claude Code sends by itself to resume
	// work, after a permission was granted or after a usage limit reset.
	IsAutoContinuation bool

	// PromptSource carries the top-level "promptSource" field Claude Code
	// (CLI >= 2.1.165) writes on some user entries (see the PromptSource*
	// constants). Empty when the field is absent: older CLI versions never
	// wrote it, and even on current CLI it marks only entries that start a
	// turn — injections and mid-turn relays never carry it (ADR-009).
	PromptSource string
}

// Values of UserMessage.PromptSource, per ADR-009.
const (
	PromptSourceTyped              = "typed"
	PromptSourceSDK                = "sdk"
	PromptSourceSystem             = "system"
	PromptSourceQueued             = "queued"
	PromptSourceSuggestionAccepted = "suggestion_accepted"
)

// IsHumanPromptSource reports whether source names a promptSource value that
// always marks a human-authored entry, so it overrules a harness verdict
// from classifyHarnessUserMessage's text-based classifiers (ADR-009 decision
// 4): "typed", "queued", "suggestion_accepted". It excludes "system" (the
// harness) and "sdk": "sdk" marks which driver ran the session, not who
// authored a given entry, and harness injections (task-notifications, stop
// hooks, ...) inherit it from the surrounding sdk-driven session just like a
// human-typed prompt does. A recognized harness shape therefore wins over an
// "sdk" promptSource instead of being overridden by it (ADR-009 amendment,
// regression on session 5646d1ce).
func IsHumanPromptSource(source string) bool {
	switch source {
	case PromptSourceTyped, PromptSourceQueued, PromptSourceSuggestionAccepted:
		return true
	default:
		return false
	}
}

// IsClassifiedAsHarness reports whether classifyHarnessUserMessage (or its
// isMeta-linked siblings) recognized this message as harness-injected,
// independent of PromptSource. ADR-009 decision 4: when a human
// PromptSource disagrees with this verdict, PromptSource wins.
func (u UserMessage) IsClassifiedAsHarness() bool {
	return u.IsCompactedHarnessInjection() || u.IsSystemReminder || u.IsContextUsage
}

// IsCompactedHarnessInjection reports whether this message is a harness
// injection that is rendered in compact form rather than dropped or shown
// under the user role. This is the single enumeration of that set: stats.go
// (raw-side accounting) and render.go's per-flag dispatch (each flag needs
// its own compact form, so the dispatch itself is not collapsed into this
// method) both derive from it, keeping the set from drifting between the two
// call sites the way it did before ADR-008.
//
// IsSystemReminder/IsContextUsage are dropped outright, not compacted, so
// they stay out of this set. IsMidTurnUserMessage is the only excluded flag
// rendered under the user role: it relays the user's own message verbatim
// (render.go). IsWorkflowUserRequest also relays the user's own request
// verbatim, but despite that it is rendered compacted under the harness role
// (render.go), because the frame it arrives in is itself a harness
// injection — so it belongs in this set, not alongside IsMidTurnUserMessage.
func (u UserMessage) IsCompactedHarnessInjection() bool {
	return u.IsSkillInjection || u.IsTeammateMessage ||
		u.IsCommandInjection || u.IsTaskNotification ||
		u.IsCompactionSummary || u.IsStopHookGoal ||
		u.IsAgentsStopped || u.IsInterrupted ||
		u.IsCoordinatorMessage || u.IsContinuePrompt ||
		u.IsForkBoilerplate || u.IsNoVisibleOutputNudge ||
		u.IsWorkflowUserRequest || u.IsWorkflowComputedTask ||
		u.IsHandbackNudge || u.IsStructuredOutputNudge ||
		u.IsCutOffResumeNudge || u.IsStopHookFeedback ||
		u.IsInvocationNotice || u.UsageLimitNote != "" || u.IsAutoContinuation
}

// CountsAsTurn reports whether this message starts a unit of agent work: an
// incoming prompt that runs until the agent stops. It is the denominator of
// the cost model's K.
//
// The numerator counts every API call regardless of what triggered it, so
// anything that wakes the agent has to count here or the ratio divides two
// different populations. Which kinds those are was measured rather than
// argued, by checking what actually follows each kind in 120 transcripts: a
// teammate message (94%), a background-task notification (89%) and a
// compaction summary (100%) each drive an API call, while an interruption
// sentinel and an agents-stopped notice drive none (0% each).
//
// The kinds that return false despite preceding an API call are the ones
// that arrive as the tail of an invocation something else already started:
// skill and command injections, the Stop hook notice that follows a /goal,
// the notice that a skill was re-invoked, and the exact-text continuation
// prompt that resumes a background invocation. Counting those would count
// one turn twice. CommandMarker is false for the same reason; ADR-008's open
// questions cover attributing a slash command's turn to one of its entries.
//
// IsCoordinatorMessage and IsForkBoilerplate count by the same reasoning as a
// teammate message — each is another Claude session (a coordinator, or the
// parent that forked a worker) starting a round of work — rather than by the
// same by-observation test: both are too rare in the sample (3 and 5
// messages) to measure what follows them reliably. IsNoVisibleOutputNudge
// counts because it is a nudge to keep working, not a report of it: it does
// not describe a round already underway. IsHandbackNudge,
// IsStructuredOutputNudge, and IsCutOffResumeNudge count for the same
// reason — each demands a new response, not a report of one already given.
//
// IsInvocationNotice, UsageLimitNote and IsAutoContinuation keep counting as
// they did when they were still read as plain messages: classifying them was
// a labelling fix, and no sample measures what follows them.
//
// IsMidTurnUserMessage is false: the harness's own wording says the message
// "arrives ... within the running turn," so it does not start a new one —
// same reasoning as the injections that arrive alongside the turn that
// triggered them. IsWorkflowUserRequest is false for the same reason: it
// arrives immediately before IsWorkflowComputedTask, the frame that actually
// starts the subagent's work (measured 0/108 vs. 95/108, harness drift
// 2026-09).
func (u UserMessage) CountsAsTurn() bool {
	// An agents-stopped notice is the tail of an already-running background
	// agent's cancellation, not a new prompt — measured 0/7 for the
	// singular wording (harness drift 2026-09), matching the plural
	// wording's original 0/4 (ADR-008). Checked ahead of the promptSource
	// rule below because every sampled notice, singular and plural, carries
	// promptSource="system", which that rule would otherwise count as a
	// turn. Reader.go's human-source reset (ADR-009 decision 4) means
	// IsAgentsStopped never co-occurs with a human promptSource, so this
	// can't shadow a real typed message.
	if u.IsAgentsStopped {
		return false
	}
	// ADR-009: a message that carries promptSource always started a turn —
	// measured 89-98% across all five values, including "system" (the
	// task-notification/stop-hook/etc. table above only still matters for
	// the 44% of messages with no promptSource at all). Exception: "sdk" on
	// a body a text classifier recognized as a harness shape is inherited
	// from the sdk-driven session, not evidence this particular entry
	// started a turn (same reasoning as IsHumanPromptSource), so those defer
	// to the per-shape verdict below instead of the blanket true.
	if u.PromptSource != "" && !(u.PromptSource == PromptSourceSDK && u.IsClassifiedAsHarness()) {
		return true
	}
	if u.CommandMarker != "" {
		return false
	}
	if u.IsTeammateMessage || u.IsTaskNotification || u.IsCompactionSummary ||
		u.IsCoordinatorMessage || u.IsForkBoilerplate || u.IsNoVisibleOutputNudge ||
		u.IsWorkflowComputedTask || u.IsHandbackNudge || u.IsStructuredOutputNudge ||
		u.IsCutOffResumeNudge || u.IsStopHookFeedback ||
		u.IsInvocationNotice || u.UsageLimitNote != "" || u.IsAutoContinuation {
		return true
	}
	return !u.IsCommandNoise &&
		!u.IsCaveat &&
		!u.IsSkillInjection &&
		!u.IsCommandInjection &&
		!u.IsContextUsage &&
		!u.IsSystemReminder &&
		!u.IsInterrupted &&
		!u.IsStopHookGoal &&
		!u.IsContinuePrompt &&
		!u.IsMidTurnUserMessage &&
		!u.IsWorkflowUserRequest
}

type Usage struct {
	InputTokens              int
	CacheCreationInputTokens int
	CacheReadInputTokens     int
	OutputTokens             int

	// CacheWrite5mTokens and CacheWrite1hTokens split CacheCreationInputTokens
	// by cache TTL. Both are 0 when the transcript has no TTL breakdown, and
	// their sum can fall short of CacheCreationInputTokens when part of the
	// write is unclassified.
	CacheWrite5mTokens int
	CacheWrite1hTokens int
}

// ContextTokens returns the total context window size for this API call:
// direct input plus both cache layers.
func (u Usage) ContextTokens() int {
	return u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
}

func (u *Usage) Equal(other *Usage) bool {
	if u == nil || other == nil {
		return u == other
	}
	return u.InputTokens == other.InputTokens &&
		u.CacheCreationInputTokens == other.CacheCreationInputTokens &&
		u.CacheReadInputTokens == other.CacheReadInputTokens &&
		u.OutputTokens == other.OutputTokens &&
		u.CacheWrite5mTokens == other.CacheWrite5mTokens &&
		u.CacheWrite1hTokens == other.CacheWrite1hTokens
}

type AssistantMessage struct {
	Text     string
	Thinking []string
	ToolUses []ToolUse
	Usage    *Usage

	// IsAPIError marks a message Claude Code wrote itself to report a failed
	// API call or a usage limit (top-level isApiErrorMessage). Its Text is
	// the error, not something the model said.
	IsAPIError bool
}

type ToolUse struct {
	ID    string
	Name  string
	Input ToolInput
	Cwd   string
}

type ToolInput struct {
	Raw map[string]any
}

func (i ToolInput) String(key string) string {
	if v, ok := i.Raw[key].(string); ok {
		return v
	}
	return ""
}

func (i ToolInput) MarshalNoEscape() string {
	if i.Raw == nil {
		return "{}"
	}
	return MarshalNoEscape(i.Raw)
}

// MarshalNoEscape JSON-encodes v without HTML escaping.
// Returns "{}" for nil values or encoding errors.
func MarshalNoEscape(v any) string {
	if v == nil {
		return "{}"
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "{}"
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// ToolShortID returns the last 4 characters of a tool_use_id as a short identifier.
func ToolShortID(id string) string {
	if len(id) <= 4 {
		return id
	}
	return id[len(id)-4:]
}

// ShortID truncates id to maxLen characters.
func ShortID(id string, maxLen int) string {
	if len(id) > maxLen {
		return id[:maxLen]
	}
	return id
}

type ToolResult struct {
	ToolUseID string
	Success   bool
	Text      string
	RawName   string
	// PersistedOutputPath is the file recorded by the harness when Text is only a Bash preview.
	PersistedOutputPath string
	// HandbackAgentID links an Agent launch or completion to a report delivered separately.
	HandbackAgentID  string
	IsHandbackNotice bool

	// DiffStat carries the parsed structuredPatch summary for a successful
	// Edit/Write result (ADR-003 decision 3), computed by the codec from
	// toolUseResult. Nil means no diff info is available (wrong tool, or
	// structuredPatch/content missing or unparsable) — Summary() then falls
	// back to the bare status line it always rendered.
	DiffStat *DiffStat
}

// DiffStat summarizes a successful Edit's structuredPatch hunks or a
// successful Write's new-file content.
type DiffStat struct {
	// IsNewFile distinguishes a Write result (new file, line count from
	// content) from an Edit result (hunk-based +/- counts).
	IsNewFile bool

	// Edit fields: +/- line counts summed across every hunk, NewStartLine
	// taken from the first hunk, HunkCount the total number of hunks.
	Additions    int
	Deletions    int
	NewStartLine int
	HunkCount    int

	// NewFileLines is Write's new-file line count, derived from content.
	NewFileLines int
}

func (r ToolResult) Status() string {
	if r.Success {
		return "ok"
	}
	return "FAILED"
}

const (
	// successExcerptMaxRunes aligns the single-line summary budget with failure
	// excerpts (200 runes covers >92% of real first lines without multi-line bloat).
	successExcerptMaxRunes = 200
	// failureExcerptMaxRunes is the single-line fallback budget.
	failureExcerptMaxRunes = 200
)

// Summary renders the "-> ..." tail appended after a tool call's label.
//
// Success is the default state and carries no marker (ADR-007 decision 3):
// 1,550 of 1,604 tool calls in the measured session succeeded, so naming it
// on every line taxed every line for information the reader already assumes.
// Only FAILED is announced. A successful call still shows its excerpt or diff
// stat, introduced by the same "->" arrow so the call and its result stay
// visually separable.
func (r ToolResult) Summary() string {
	if r.Success {
		if r.IsHandbackNotice {
			return ""
		}
		if diff := r.diffSummary(); diff != "" {
			return diff
		}
		switch r.RawName {
		case ToolRead, ToolWrite, ToolEdit:
			return ""
		case ToolAgent:
			trimmed := strings.TrimSpace(r.Text)
			if strings.HasPrefix(trimmed, "Spawned successfully.") || strings.HasPrefix(trimmed, "Async agent launched successfully.") {
				return ""
			}
			if excerpt := firstMeaningfulSuccessLine(r.Text, failureExcerptMaxRunes); excerpt != "" {
				return fmt.Sprintf(" -> %s", excerpt)
			}
			return ""
		}
		if excerpt := firstMeaningfulSuccessLine(r.Text, successExcerptMaxRunes); excerpt != "" {
			return fmt.Sprintf(" -> %s", excerpt)
		}
		return ""
	}
	if excerpt := firstMeaningfulErrorLine(r.Text, failureExcerptMaxRunes); excerpt != "" {
		return fmt.Sprintf(" -> %s: %s", r.Status(), excerpt)
	}
	return fmt.Sprintf(" -> %s", r.Status())
}

// diffSummary renders the ADR-003 decision 3 diff/new-file annotation for a
// successful Edit/Write result. Returns "" when DiffStat wasn't computed (the
// codec couldn't find a structuredPatch/content to parse), so Summary() falls
// back to the bare status line.
func (r ToolResult) diffSummary() string {
	if r.DiffStat == nil {
		return ""
	}
	// A failed Edit/Write keeps its FAILED marker; a successful one shows the
	// diff stat alone, since the stat itself is proof the edit landed.
	status := ""
	if !r.Success {
		status = " " + r.Status()
	}
	if r.DiffStat.IsNewFile {
		return fmt.Sprintf(" ->%s (new file, %d lines)", status, r.DiffStat.NewFileLines)
	}
	summary := fmt.Sprintf(" ->%s (+%d, -%d @ L%d", status, r.DiffStat.Additions, r.DiffStat.Deletions, r.DiffStat.NewStartLine)
	if r.DiffStat.HunkCount > 1 {
		summary += fmt.Sprintf(", %d hunks", r.DiffStat.HunkCount)
	}
	return summary + ")"
}

// catLineNumberPrefix matches "cat -n" style line-number prefixes ("   12\t")
// that Read/Edit tool output prepends to every line — noise, not error content.
var catLineNumberPrefix = regexp.MustCompile(`^\s*\d+\t`)

// bareExitCodeLine matches a standalone "Exit code N" line. The code is
// already reflected in the FAILED status token, so per ADR-003 it is skipped
// when picking an excerpt in favor of the actual error line beneath it.
var bareExitCodeLine = regexp.MustCompile(`^Exit code \d+\s*$`)

// isNoiseExcerptLine reports whether line is one of the known-noise shapes
// that should be skipped when picking a failure excerpt (ADR-003 decision 2).
// "hook error" matches PreToolUse/PostToolUse hook rejection preamble lines,
// which name the hook stage rather than the actual failure — the reader wants
// what's beneath it, not the wrapper.
func isNoiseExcerptLine(line string) bool {
	return catLineNumberPrefix.MatchString(line) ||
		bareExitCodeLine.MatchString(line) ||
		strings.Contains(line, "hook error")
}

// progressLine matches a line where a tool announces what it is about to do
// rather than what it found: "Checking formatting...", "[STARTED] Backing up
// original state...", "> nccu-toolkit@1.17.0 dev". The answer is below it.
var progressLine = regexp.MustCompile(`^(?:\[[A-Z][A-Z ]*\]|>\s|(?:Checking|Running|Loading|Installing|Fetching|Building|Compiling|Starting)\b)`)

// versionBanner matches a short line whose payload is a version stamp, the
// shape a test runner prints before any result ("RUN v4.0.18").
var versionBanner = regexp.MustCompile(`^.{0,40}\bv?\d+\.\d+\.\d+\b.{0,10}$`)

// sectionHeaderMarkers are the rules a script echoes around its own headings.
// A heading is recognized only when the same marker closes the line, so a
// diff's "--- a/file.go" is not mistaken for one.
var sectionHeaderMarkers = []string{"===", "---", "***"}

// isEchoedSectionHeader reports whether line is a heading a script printed to
// label the output beneath it ("=== branch 落後/超前 staging ===",
// "--- HEAD ---") rather than output of its own.
func isEchoedSectionHeader(line string) bool {
	for _, marker := range sectionHeaderMarkers {
		if len(line) > 2*len(marker) && strings.HasPrefix(line, marker) && strings.HasSuffix(line, marker) {
			return true
		}
	}
	return false
}

// isSuccessNoiseLine reports the extra shapes skipped when picking an excerpt
// from a SUCCESSFUL result (ADR-007 decision 1). They are deliberately not
// applied to failures: a line that is banner-shaped in passing output can be
// the error itself in failing output, and ADR-004 keeps failure information.
func isSuccessNoiseLine(line string) bool {
	return isNoiseExcerptLine(line) ||
		isEchoedSectionHeader(line) ||
		progressLine.MatchString(line) ||
		versionBanner.MatchString(line)
}

// firstMeaningfulErrorLine returns the first non-noise line of text, skipping
// cat -n prefixes, bare "Exit code N" lines, and hook boilerplate so the
// excerpt surfaces the actual error instead of the noise around it. If every
// line is noise, it falls back to the first non-empty line rather than
// dropping the excerpt entirely.
func firstMeaningfulErrorLine(text string, maxRunes int) string {
	return firstMeaningfulLine(text, maxRunes, isNoiseExcerptLine)
}

// firstMeaningfulSuccessLine is firstMeaningfulErrorLine's counterpart for a
// successful result. Before ADR-007 the success path took the first non-empty
// line with no filtering at all, which surfaced `gh`'s usage banner as the
// state of a pull request and a script's own "--- HEAD ---" as the state of a
// working tree.
func firstMeaningfulSuccessLine(text string, maxRunes int) string {
	return firstMeaningfulLine(text, maxRunes, isSuccessNoiseLine)
}

// firstMeaningfulLine returns the first line of text that isNoise rejects
// nothing about, with terminal escape sequences removed. Falling back to the
// first non-empty line keeps an excerpt when every line looks like noise,
// rather than reporting a bare status for a call that did produce output.
// Lines are visited without materializing the full strings.Split slice, and
// StripANSI only runs on a line that actually contains an escape byte —
// tool output is rarely ANSI-colored, so most lines skip the regexp entirely.
func firstMeaningfulLine(text string, maxRunes int, isNoise func(string) bool) string {
	var firstNonEmpty string
	remaining := text
	for {
		raw, rest, hasMore := strings.Cut(remaining, "\n")
		if strings.IndexByte(raw, '\x1b') >= 0 {
			raw = StripANSI(raw)
		}
		line := strings.TrimSpace(raw)
		if line != "" {
			if firstNonEmpty == "" {
				firstNonEmpty = line
			}
			if !isNoise(line) {
				return Truncate(line, maxRunes)
			}
		}
		if !hasMore {
			break
		}
		remaining = rest
	}
	return Truncate(firstNonEmpty, maxRunes)
}

type NoiseEvent struct {
	Text           string
	HandbackReport *HandbackReport
}

type HandbackReport struct {
	AgentID string
	Text    string
}

// DiscardedRecord describes a transcript record whose type is neither
// conversation nor listed noise, so the reader dropped it. It exists only so
// `audit` can show what was dropped; the event carries no Timestamp so it
// cannot be taken for the session's first or last event.
type DiscardedRecord struct {
	// Chars is the rune count of the whole JSONL line.
	Chars int
	// HasMessageRole is true when the record carries message.role, the shape
	// a conversation record has.
	HasMessageRole bool
	// IsKnown is true when the type is a recognized non-conversation type
	// (a request copy or metadata) that is safe to drop.
	IsKnown bool
}

func Truncate(s string, maxRunes int) string {
	// Byte length >= rune count, so a string within maxRunes bytes is
	// guaranteed within maxRunes runes — a fast early return that avoids
	// allocating a rune slice for the common short-string case.
	if len(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}
