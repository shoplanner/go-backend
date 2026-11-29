package shoplannerctl_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"go-backend/internal/shoplannerctl"
)

func TestStdinPrompter_NonTerminalReadsLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "in")
	require.NoError(t, os.WriteFile(path, []byte("alice\r\nsecret pw\n"), 0o600))
	in, err := os.Open(path)
	require.NoError(t, err)
	defer in.Close()

	var prompts bytes.Buffer
	p := shoplannerctl.NewStdinPrompter(in, &prompts)

	// Labels are printed verbatim, like restish's own prompter does, so the auth handler's "login: " reads
	// the same in watch as in restish commands.
	login, err := p.Prompt("login: ")
	require.NoError(t, err)
	require.Equal(t, "alice", login)

	password, err := p.PromptSecret("password: ")
	require.NoError(t, err)
	require.Equal(t, "secret pw", password)

	require.Equal(t, "login: password: ", prompts.String())

	_, err = p.Prompt("again: ")
	require.Error(t, err)
}
