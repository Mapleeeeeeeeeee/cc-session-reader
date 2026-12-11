package claudecodec

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ReadPersistedOutput reads a regular file directly inside the session's tool-results directory.
func (Codec) ReadPersistedOutput(transcriptPath, outputPath string) (string, error) {
	transcript, err := filepath.Abs(transcriptPath)
	if err != nil {
		return "", err
	}
	sessionDir := strings.TrimSuffix(transcript, filepath.Ext(transcript))
	resultsDir := filepath.Join(sessionDir, "tool-results")
	if !filepath.IsAbs(outputPath) || filepath.Dir(outputPath) != resultsDir {
		return "", errors.New("recorded path is outside the session's tool-results directory")
	}
	projectDir, err := filepath.EvalSymlinks(filepath.Dir(sessionDir))
	if err != nil {
		return "", err
	}
	resolvedPath, err := filepath.EvalSymlinks(outputPath)
	if err != nil {
		return "", err
	}
	expectedPath := filepath.Join(projectDir, filepath.Base(sessionDir), "tool-results", filepath.Base(outputPath))
	if resolvedPath != expectedPath {
		return "", errors.New("recorded path redirects away from the session's output file")
	}
	info, err := os.Stat(resolvedPath)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("recorded output is not a regular file")
	}
	data, err := os.ReadFile(resolvedPath)
	return string(data), err
}
