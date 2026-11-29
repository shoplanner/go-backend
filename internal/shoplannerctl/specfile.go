// Package shoplannerctl holds the parts of the shoplannerctl CLI that restish does not provide:
// the base URL, the on-disk copy of the embedded spec, the WebSocket watcher and a stdin prompter.
package shoplannerctl

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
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

var (
	// ErrInvalidBaseURL is returned for a base URL that is not an absolute URL with a scheme and a host.
	ErrInvalidBaseURL = errors.New("invalid base URL")
	// ErrNoSpecServer is returned when the spec declares no server URL to take the API path from.
	ErrNoSpecServer = errors.New("spec declares no server URL")
)

// BaseURL returns SHOPLANNER_URL, or DefaultBaseURL when it is unset, without a trailing slash. It is the
// raw setting: pass it through ResolveBaseURL before use.
func BaseURL() string {
	if v := strings.TrimSpace(os.Getenv(BaseURLEnv)); v != "" {
		return strings.TrimRight(v, "/")
	}

	return DefaultBaseURL
}

// ResolveBaseURL turns a configured server URL into the API root every command works under. A URL without a
// path of its own (http://host:3000 or http://host:3000/) gets the path of the spec's first server appended
// (/api/v1); any other path is kept as given, so http://host:3000/api/v1 stays as it is. The result has no
// trailing slash.
//
// restish, the auth handler and watch all get the result, so they agree on the prefix: restish resolves the
// spec's relative server against it to the same path and adds nothing, while the handler and watch append
// their paths (/auth/login, /lists/{id}/ws) to it directly.
func ResolveBaseURL(raw string, spec []byte) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidBaseURL, err)
	}

	if u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("%w: %q needs a scheme and a host, e.g. http://localhost:3000", ErrInvalidBaseURL, raw)
	}

	if u.Path == "" || u.Path == "/" {
		apiPath, err := specServerPath(spec)
		if err != nil {
			return "", err
		}

		u.Path, u.RawPath = apiPath, ""
	}

	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = strings.TrimRight(u.RawPath, "/")

	return u.String(), nil
}

// specServerPath returns the path of the spec's first server URL without a trailing slash: "/api/v1" for
// the relative server openapi3.gen.json declares, "" for a server at the root.
func specServerPath(spec []byte) (string, error) {
	var doc struct {
		Servers []struct {
			URL string `json:"url"`
		} `json:"servers"`
	}

	if err := json.Unmarshal(spec, &doc); err != nil {
		return "", fmt.Errorf("parse spec: %w", err)
	}

	if len(doc.Servers) == 0 || doc.Servers[0].URL == "" {
		return "", ErrNoSpecServer
	}

	server, err := url.Parse(doc.Servers[0].URL)
	if err != nil {
		return "", fmt.Errorf("parse spec server URL: %w", err)
	}

	return strings.TrimRight(server.Path, "/"), nil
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
