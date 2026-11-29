// Package shoplannerctl holds the parts of the shoplannerctl CLI that restish does not provide:
// the base URL, the on-disk copy of the embedded spec, the WebSocket watcher and a stdin prompter.
package shoplannerctl

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	// DefaultBaseURL is the API root used when SHOPLANNER_URL is unset. It includes /api/v1: the spec's
	// relative server URL resolves to the same path, so generated operations append only their own path.
	DefaultBaseURL = "http://localhost:3000/api/v1"

	// BaseURLEnv overrides DefaultBaseURL for every command.
	BaseURLEnv = "SHOPLANNER_URL"

	specFileName = "openapi3.json"
	dirPerm      = 0o750
)

// BaseURL returns SHOPLANNER_URL, or DefaultBaseURL when it is unset, without a trailing slash.
func BaseURL() string {
	if v := strings.TrimSpace(os.Getenv(BaseURLEnv)); v != "" {
		return strings.TrimRight(v, "/")
	}

	return DefaultBaseURL
}

// MaterializeSpec writes spec to <dir>/openapi3.json unless the file already holds exactly these bytes,
// and returns the path. restish loads specs from files only, and leaving an unchanged file alone keeps its
// spec cache valid between runs.
func MaterializeSpec(dir string, spec []byte) (string, error) {
	path := filepath.Join(dir, specFileName)

	current, err := os.ReadFile(path)
	if err == nil && bytes.Equal(current, spec) {
		return path, nil
	}

	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("read spec %s: %w", path, err)
	}

	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return "", fmt.Errorf("create spec dir: %w", err)
	}

	// Write to a temporary file and rename it, so a concurrent invocation never reads a partial spec.
	tmp, err := os.CreateTemp(dir, specFileName+".*")
	if err != nil {
		return "", fmt.Errorf("create spec file: %w", err)
	}

	defer func() { _ = os.Remove(tmp.Name()) }()

	if _, err := tmp.Write(spec); err != nil {
		_ = tmp.Close()

		return "", fmt.Errorf("write spec file: %w", err)
	}

	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close spec file: %w", err)
	}

	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", fmt.Errorf("install spec file: %w", err)
	}

	return path, nil
}
