package claudecodec

import (
	"errors"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Mapleeeeeeeeeee/cc-session-reader/internal/session"
)

var subagentID = regexp.MustCompile(`^[[:xdigit:]]+$`)

// ReadSubagentReport returns the latest successfully delivered report at the
// notification time. An absent companion transcript or report returns an empty string.
func (Codec) ReadSubagentReport(transcriptPath, agentID, notificationTime string) (string, error) {
	before, err := time.Parse(time.RFC3339Nano, notificationTime)
	if err != nil || !subagentID.MatchString(agentID) {
		return "", nil
	}
	path := filepath.Join(strings.TrimSuffix(transcriptPath, filepath.Ext(transcriptPath)), "subagents", "agent-"+agentID+".jsonl")
	type report struct {
		text string
		sent time.Time
	}
	pending := make(map[string]report)
	var latest report
	err = ReadFile(path, func(event session.Event) error {
		if event.Assistant != nil {
			sent, err := time.Parse(time.RFC3339Nano, event.Timestamp)
			if err == nil && !sent.After(before) {
				for _, call := range event.Assistant.ToolUses {
					if call.Name == "SubagentHandback" {
						pending[call.ID] = report{text: call.Input.String("message"), sent: sent}
					}
				}
			}
		}
		if event.Tool != nil {
			delivered, ok := pending[event.Tool.ToolUseID]
			delete(pending, event.Tool.ToolUseID)
			if ok && event.Tool.Success && delivered.text != "" && !delivered.sent.Before(latest.sent) {
				latest = delivered
			}
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return latest.text, nil
}
