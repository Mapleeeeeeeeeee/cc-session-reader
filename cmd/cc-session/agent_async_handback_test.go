package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mapleeeeeeeeeee/cc-session-reader/internal/parser"
)

// Regression: Expanding a completed background Agent returned its launch acknowledgment.
func TestAgentHandback_GivenBackgroundAgent_WhenExpanded_ThenShowsReportIfDelivered(t *testing.T) {
	const (
		sessionID = "12345678-1234-1234-1234-123456789abc"
		launch    = "Async agent launched successfully."
		report    = "Export checked.\nNo duplicates found."
	)
	tests := []struct {
		name       string
		attachment string
		want       string
	}{
		{name: "still running", want: launch},
		{
			name:       "report delivered",
			attachment: `{"type":"attachment","attachment":{"type":"queued_command","origin":{"kind":"peer","from":"background-agent","handback":true,"handbackReportText":"Export checked.\nNo duplicates found."}}}`,
			want:       report,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projectsDir := t.TempDir()
			projectDir := filepath.Join(projectsDir, "project")
			if err := os.Mkdir(projectDir, 0o755); err != nil {
				t.Fatal(err)
			}
			transcript := strings.Join([]string{
				`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_agent_BG12","name":"Agent","input":{"description":"Review export","run_in_background":true}}]}}`,
				`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_agent_BG12","content":"` + launch + `"}]},"toolUseResult":{"status":"async_launched","agentId":"background-agent","agentType":"Explore"}}`,
				tt.attachment,
			}, "\n")
			if err := os.WriteFile(filepath.Join(projectDir, sessionID+".jsonl"), []byte(transcript), 0o600); err != nil {
				t.Fatal(err)
			}
			store := parser.Store{ProjectsDir: projectsDir}
			var stdout, stderr bytes.Buffer
			if err := runRead([]string{sessionID, "-max-lines", "0"}, &stdout, &stderr, store, testReader); err != nil {
				t.Fatal(err)
			}
			if got := strings.TrimSpace(stdout.String()); got != "[Agent#BG12] Review export -> "+launch {
				t.Errorf("read = %q, want the unchanged background launch line", got)
			}
			stdout.Reset()
			stderr.Reset()
			if err := runExpand([]string{sessionID, "BG12"}, &stdout, &stderr, store, testReader); err != nil {
				t.Fatal(err)
			}
			_, result, ok := strings.Cut(stdout.String(), "Result (ok):\n")
			if !ok || result != tt.want+"\n\n" {
				t.Fatalf("expand result = %q, want %q", result, tt.want)
			}
		})
	}
}
