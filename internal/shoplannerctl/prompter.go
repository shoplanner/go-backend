package shoplannerctl

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// ErrNoInput is returned when the input ends before a value was entered.
var ErrNoInput = errors.New("no input")

// StdinPrompter implements restish's auth.Prompter on a file, normally os.Stdin. It is what commands that
// run outside restish (watch) hand to the auth handler. Secrets are read without echo when the file is a
// terminal and as plain lines otherwise, so piped input works.
type StdinPrompter struct {
	in     *os.File
	reader *bufio.Reader
	out    io.Writer
}

// NewStdinPrompter reads answers from in and writes prompts to out.
func NewStdinPrompter(in *os.File, out io.Writer) *StdinPrompter {
	return &StdinPrompter{in: in, reader: bufio.NewReader(in), out: out}
}

// Prompt asks for a visible value.
func (p *StdinPrompter) Prompt(prompt string) (string, error) {
	p.ask(prompt)

	return p.readLine()
}

// PromptSecret asks for a value without echoing it when reading from a terminal.
func (p *StdinPrompter) PromptSecret(prompt string) (string, error) {
	p.ask(prompt)

	fd := int(p.in.Fd()) //nolint:gosec // a file descriptor always fits in int
	if !term.IsTerminal(fd) {
		return p.readLine()
	}

	secret, err := term.ReadPassword(fd)
	_, _ = fmt.Fprintln(p.out)

	if err != nil {
		return "", fmt.Errorf("read secret: %w", err)
	}

	return string(secret), nil
}

// ask prints the label verbatim, as restish's prompter does, so a handler's "login: " reads the same in both.
func (p *StdinPrompter) ask(prompt string) {
	_, _ = fmt.Fprint(p.out, prompt)
}

func (p *StdinPrompter) readLine() (string, error) {
	line, err := p.reader.ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		if errors.Is(err, io.EOF) {
			return "", ErrNoInput
		}

		return "", fmt.Errorf("read input: %w", err)
	}

	return strings.TrimRight(line, "\r\n"), nil
}
