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

// Regression: Expand returned the Bash preview even when the session retained its full output on disk.
func TestRunExpand_GivenPersistedBashOutput_WhenExpandedByOriginalID_ThenReadsTheSessionFile(t *testing.T) {
	const sessionID = "12345678-1234-1234-1234-123456789abc"
	const preview = "<persisted-output>\nPreview (first 2KB):\nfirst line\n</persisted-output>"
	const fullOutput = "first line\n\nText beyond the preview.\n"
	tests := []struct {
		name       string
		file       string
		want       string
		wantNotice bool
	}{
		{name: "full output exists", file: "inside", want: fullOutput},
		{name: "output file was removed", file: "missing", want: preview, wantNotice: true},
		{name: "metadata points outside this session", file: "outside", want: preview, wantNotice: true},
		{name: "symlink points outside this session", file: "symlink", want: preview, wantNotice: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projectsDir := t.TempDir()
			projectDir := filepath.Join(projectsDir, "project")
			resultsDir := filepath.Join(projectDir, sessionID, "tool-results")
			if err := os.MkdirAll(resultsDir, 0o755); err != nil {
				t.Fatal(err)
			}
			resultPath := filepath.Join(resultsDir, "result.txt")
			if tt.file == "inside" {
				if err := os.WriteFile(resultPath, []byte(fullOutput), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tt.file == "outside" || tt.file == "symlink" {
				outside := filepath.Join(projectDir, "unrelated.txt")
				if err := os.WriteFile(outside, []byte("Unrelated content."), 0o600); err != nil {
					t.Fatal(err)
				}
				if tt.file == "outside" {
					resultPath = outside
				} else if err := os.Symlink(outside, resultPath); err != nil {
					t.Skipf("cannot create a symlink on this system: %v", err)
				}
			}
			outputJSON, err := json.Marshal(preview)
			if err != nil {
				t.Fatal(err)
			}
			pathJSON, err := json.Marshal(resultPath)
			if err != nil {
				t.Fatal(err)
			}
			result := fmt.Sprintf(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_bash_Ua6d","content":%s}]},"toolUseResult":{"persistedOutputPath":%s}}`, outputJSON, pathJSON)
			transcript := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_bash_Ua6d","name":"Bash","input":{"command":"print report"}}]}}` + "\n" + result + "\n"
			if err := os.WriteFile(filepath.Join(projectDir, sessionID+".jsonl"), []byte(transcript), 0o600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			store := parser.Store{ProjectsDir: projectsDir}
			if err := runExpand([]string{sessionID, "Ua6d"}, &stdout, &stderr, store, testReader); err != nil {
				t.Fatal(err)
			}
			_, body, ok := strings.Cut(stdout.String(), "Result (ok):\n")
			if !ok || body != tt.want+"\n\n" {
				t.Fatalf("expand result = %q, want %q", body, tt.want+"\n\n")
			}
			if got := strings.Contains(stderr.String(), "could not read persisted Bash output"); got != tt.wantNotice {
				t.Fatalf("read warning = %q, want warning %v", stderr.String(), tt.wantNotice)
			}
		})
	}
}
