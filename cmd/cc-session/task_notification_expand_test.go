package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mapleeeeeeeeeee/cc-session-reader/internal/parser"
)

// Regression: Expanding a background task showed its launch response and omitted the result delivered by the harness.
func TestRunExpand_GivenTaskNotification_WhenExpandedByOriginalID_ThenShowsFinalResult(t *testing.T) {
	const (
		sessionID = "12345678-1234-1234-1234-123456789abc"
		launch    = "Async agent launched successfully."
		body      = "Checked the <result>export rows</result> element.\n\nThe empty-input case failed."
	)
	tests := []struct {
		name       string
		record     string
		taskStatus string
		wantStatus string
		wantBody   string
	}{
		{
			name:       "completed user-channel notification",
			record:     `{"type":"user","promptSource":"system","message":{"role":"user","content":%s}}`,
			taskStatus: "completed",
			wantStatus: "ok",
			wantBody:   body,
		},
		{
			name:       "failed queued notification",
			record:     `{"type":"attachment","attachment":{"type":"queued_command","origin":{"kind":"task-notification"},"prompt":%s}}`,
			taskStatus: "failed",
			wantStatus: "FAILED",
			wantBody:   body,
		},
		{
			name:       "human quotes a notification",
			record:     `{"type":"user","promptSource":"typed","message":{"role":"user","content":%s}}`,
			taskStatus: "completed",
			wantStatus: "ok",
			wantBody:   launch,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projectsDir := t.TempDir()
			projectDir := filepath.Join(projectsDir, "project")
			if err := os.Mkdir(projectDir, 0o755); err != nil {
				t.Fatal(err)
			}
			notification := fmt.Sprintf("<task-notification>\n<tool-use-id>toolu_agent_tAZQ</tool-use-id>\n<status>%s</status>\n<summary>Export check finished</summary>\n<result>\n%s\n</result>\n</task-notification>", tt.taskStatus, body)
			encoded, err := json.Marshal(notification)
			if err != nil {
				t.Fatal(err)
			}
			transcript := strings.Join([]string{
				`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_agent_tAZQ","name":"Agent","input":{"description":"Review export","run_in_background":true}}]}}`,
				`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_agent_tAZQ","content":"` + launch + `"}]},"toolUseResult":{"status":"async_launched","agentId":"background-agent","agentType":"Explore"}}`,
				fmt.Sprintf(tt.record, encoded),
			}, "\n")
			if err := os.WriteFile(filepath.Join(projectDir, sessionID+".jsonl"), []byte(transcript), 0o600); err != nil {
				t.Fatal(err)
			}
			store := parser.Store{ProjectsDir: projectsDir}
			var stdout, stderr bytes.Buffer
			if err := runExpand([]string{sessionID, "tAZQ"}, &stdout, &stderr, store, testReader); err != nil {
				t.Fatal(err)
			}
			_, result, ok := strings.Cut(stdout.String(), "Result ("+tt.wantStatus+"):\n")
			if !ok || result != tt.wantBody+"\n\n" {
				t.Fatalf("expand output = %q, want final status %q and result %q", stdout.String(), tt.wantStatus, tt.wantBody)
			}
		})
	}
}
