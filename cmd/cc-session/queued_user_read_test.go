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

// Regression: The reader dropped queued human prompts when the harness wrote them as attachments.
func TestRunRead_GivenQueuedHumanPrompt_WhenDeliveryIsRecorded_ThenPrintsOriginalTextOncePerMessage(t *testing.T) {
	const sessionID = "12345678-1234-1234-1234-123456789abc"
	const prompt = "Please keep this exact line.\n\nSecond paragraph."
	text, err := json.Marshal(prompt)
	if err != nil {
		t.Fatal(err)
	}
	const user = `{"type":"user","uuid":"original","timestamp":"2026-12-11T01:00:02Z","promptSource":"queued","message":{"role":"user","content":%s}}`
	const attachment = `{"type":"attachment","uuid":"%s","timestamp":"2026-12-11T01:00:02Z","renderedRole":"system","attachment":{"type":"queued_command","commandMode":"prompt","humanTurn":true,"origin":{"kind":"human"},"source_uuid":"%s","delivery_id":"delivery","prompt":%s}}`
	const copyOfRequest = `{"type":"api-request-blob","message":{"role":"user","content":%s}}`
	const separateUser = `{"type":"user","uuid":"separate","timestamp":"2026-12-11T01:00:03Z","promptSource":"typed","message":{"role":"user","content":%s}}`
	canonical := fmt.Sprintf(user, text)
	delivered := fmt.Sprintf(attachment, "attachment", "original", text)
	deliveredWithImage := fmt.Sprintf(attachment, "attachment", "original", `[{"type":"text","text":`+string(text)+`},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]`)
	replayed := fmt.Sprintf(attachment, "replayed", "", text)
	requestCopy := fmt.Sprintf(copyOfRequest, text)
	tests := []struct {
		name    string
		records []string
		count   int
	}{
		{name: "attachment and request copy", records: []string{delivered, requestCopy}, count: 1},
		{name: "attachment has text and image blocks", records: []string{deliveredWithImage}, count: 1},
		{name: "user record before attachment", records: []string{canonical, delivered}, count: 1},
		{name: "user record after attachment", records: []string{delivered, canonical}, count: 1},
		{name: "same delivery recorded twice", records: []string{delivered, replayed}, count: 1},
		{name: "user repeats the same text in another message", records: []string{delivered, fmt.Sprintf(separateUser, text)}, count: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projectsDir := t.TempDir()
			projectDir := filepath.Join(projectsDir, "project")
			if err := os.Mkdir(projectDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(projectDir, sessionID+".jsonl"), []byte(strings.Join(tt.records, "\n")), 0o600); err != nil {
				t.Fatal(err)
			}
			store := parser.Store{ProjectsDir: projectsDir}
			var stdout, stderr bytes.Buffer
			if err := runRead([]string{sessionID, "-max-lines", "0"}, &stdout, &stderr, store, testReader); err != nil {
				t.Fatal(err)
			}
			if got := strings.Count(stdout.String(), "user:\n"+prompt); got != tt.count {
				t.Fatalf("read showed the original user message %d times, want %d\n%s", got, tt.count, stdout.String())
			}
		})
	}
}
