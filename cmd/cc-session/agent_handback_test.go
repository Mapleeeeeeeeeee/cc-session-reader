package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mapleeeeeeeeeee/cc-session-reader/internal/parser"
)

// Regression: A forwarded Agent report was hidden behind a notice that expand could not follow.
func TestAgentHandback_GivenDeliveredReport_WhenReadAndExpanded_ThenUsesOriginalToolID(t *testing.T) {
	const (
		sessionID = "12345678-1234-1234-1234-123456789abc"
		notice    = `This agent's report was delivered to you as a message from "reviewer-1" (its SubagentHandback call). Read it there; it is not repeated here.`
		report    = "Export passes.\n\nThe empty-input test is missing."
	)
	projectsDir := t.TempDir()
	projectDir := filepath.Join(projectsDir, "project")
	if err := os.Mkdir(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	transcript := strings.Join([]string{
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_agent_A123","name":"Agent","input":{"description":"Review export"}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_agent_A123","content":"` + strings.ReplaceAll(notice, `"`, `\"`) + `\n\n<usage>\ntotal_tokens: 200\n</usage>"}]},"toolUseResult":{"status":"completed","agentId":"reviewer-1","agentType":"Explore"}}`,
		`{"type":"attachment","attachment":{"type":"queued_command","origin":{"kind":"peer","from":"reviewer-1","handback":true,"handbackReportText":"Export passes.\n\nThe empty-input test is missing."}}}`,
		`{"type":"attachment","attachment":{"type":"queued_command","origin":{"kind":"peer","from":"other-agent","handback":true,"handbackReportText":"A different report."}}}`,
	}, "\n")
	if err := os.WriteFile(filepath.Join(projectDir, sessionID+".jsonl"), []byte(transcript), 0o600); err != nil {
		t.Fatal(err)
	}
	store := parser.Store{ProjectsDir: projectsDir}

	var stdout, stderr bytes.Buffer
	if err := runRead([]string{sessionID, "-max-lines", "0"}, &stdout, &stderr, store, testReader); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(stdout.String()); got != "[Agent#A123] Review export" {
		t.Errorf("read = %q, want just the tool call", got)
	}

	stdout.Reset()
	stderr.Reset()
	if err := runExpand([]string{sessionID, "A123"}, &stdout, &stderr, store, testReader); err != nil {
		t.Fatal(err)
	}
	_, result, ok := strings.Cut(stdout.String(), "Result (ok):\n")
	if !ok || result != report+"\n\n" {
		t.Fatalf("expand result = %q, want full handback report", result)
	}
}
