package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mapleeeeeeeeeee/cc-session-reader/internal/parser"
)

// Regression: A task notification could forward to a subagent whose report was only in its own transcript.
func TestRunExpand_GivenForwardedTaskNotification_WhenAgentReportedAgain_ThenShowsReportFromNotificationTime(t *testing.T) {
	const sessionID = "12345678-1234-1234-1234-123456789abc"
	const notice = `This agent's report was delivered to you as a message from \"a123\" (its SubagentHandback call). Read it there; it is not repeated here.`
	const want = "Linked report.\n\nIncludes a second paragraph."
	projectsDir := t.TempDir()
	projectDir := filepath.Join(projectsDir, "project")
	agentsDir := filepath.Join(projectDir, sessionID, "subagents")
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	main := strings.Join([]string{
		`{"type":"assistant","timestamp":"2026-12-11T01:00:00Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_agent_test","name":"Agent","input":{}}]}}`,
		`{"type":"user","timestamp":"2026-12-11T01:00:01Z","toolUseResult":{"status":"async_launched","agentId":"a123"},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_agent_test","content":"Async agent launched successfully."}]}}`,
		`{"type":"user","timestamp":"2026-12-11T01:00:05Z","promptSource":"system","message":{"role":"user","content":"<task-notification><tool-use-id>toolu_agent_test</tool-use-id><status>completed</status><result>` + notice + `</result></task-notification>"}}`,
	}, "\n")
	side := strings.Join([]string{
		`{"type":"assistant","timestamp":"2026-12-11T01:00:02Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"first","name":"SubagentHandback","input":{"message":"Linked report.\n\nIncludes a second paragraph."}}]}}`,
		`{"type":"user","timestamp":"2026-12-11T01:00:02.1Z","toolUseResult":{"success":true},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"first","content":"Delivered"}]}}`,
		`{"type":"assistant","timestamp":"2026-12-11T01:00:04Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"failed","name":"SubagentHandback","input":{"message":"Undelivered report."}}]}}`,
		`{"type":"user","timestamp":"2026-12-11T01:00:04.1Z","toolUseResult":{"success":false},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"failed","is_error":true,"content":"Failed to deliver"}]}}`,
		`{"type":"assistant","timestamp":"2026-12-11T01:00:08Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"later","name":"SubagentHandback","input":{"message":"Later report."}}]}}`,
		`{"type":"user","timestamp":"2026-12-11T01:00:08.1Z","toolUseResult":{"success":true},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"later","content":"Delivered"}]}}`,
	}, "\n")
	for path, data := range map[string]string{
		filepath.Join(projectDir, sessionID+".jsonl"): main,
		filepath.Join(agentsDir, "agent-a123.jsonl"):  side,
	} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	store := parser.Store{ProjectsDir: projectsDir}
	var stdout, stderr bytes.Buffer
	if err := runExpand([]string{sessionID, "test"}, &stdout, &stderr, store, testReader); err != nil {
		t.Fatal(err)
	}
	_, result, ok := strings.Cut(stdout.String(), "Result (ok):\n")
	if !ok || result != want+"\n\n" {
		t.Fatalf("expand result = %q, want report delivered before the notification", result)
	}
}
