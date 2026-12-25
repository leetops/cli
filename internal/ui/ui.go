// Package ui prints to the terminal and asks questions.
package ui

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/leetops/cli/manifest"
)

// ErrCancelled means that the player pressed Ctrl+C in a question.
var ErrCancelled = errors.New("cancelled")

const maxWidth = 80

// UI is a terminal, or a pair of plain streams.
type UI struct {
	In    io.Reader
	Out   io.Writer
	Color bool

	// Interactive means that a person can answer, so questions use the
	// keyboard. Terminal is the descriptor of that input.
	Interactive bool
	Terminal    int
	Width       int

	// Cancel ends a question when it is closed.
	Cancel <-chan struct{}
}

// New describes the standard streams of the process.
func New() *UI {
	in, out := int(os.Stdin.Fd()), int(os.Stdout.Fd()) //nolint:gosec // descriptors are small
	u := &UI{In: os.Stdin, Out: os.Stdout, Terminal: in, Width: maxWidth}
	if term.IsTerminal(out) {
		u.Interactive = term.IsTerminal(in)
		u.Color = os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
		if width, _, err := term.GetSize(out); err == nil && width > 0 {
			u.Width = min(width, maxWidth)
		}
	}
	return u
}

// Clean removes the characters that could control the terminal. Texts from
// scenarios are validated before, this is a second barrier.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && manifest.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

func (u *UI) style(code, s string) string {
	if !u.Color || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

// Red, Green, Yellow, Bold and Dim style a text when the terminal has color.
func (u *UI) Red(s string) string    { return u.style("31", s) }
func (u *UI) Green(s string) string  { return u.style("32", s) }
func (u *UI) Yellow(s string) string { return u.style("33", s) }
func (u *UI) Bold(s string) string   { return u.style("1", s) }
func (u *UI) Dim(s string) string    { return u.style("2", s) }

// Line prints its arguments and a line break.
func (u *UI) Line(parts ...string) {
	_, _ = fmt.Fprintln(u.Out, strings.Join(parts, ""))
}

// Step shows a task in progress. The returned function replaces it with a
// finished step, or clears it when the text is empty.
func (u *UI) Step(text string) func(done string) {
	if u.Color {
		_, _ = fmt.Fprint(u.Out, u.Dim("… "+text))
	}
	return func(done string) {
		if u.Color {
			_, _ = fmt.Fprint(u.Out, "\r\x1b[K")
		}
		if done != "" {
			u.Pass(done)
		}
	}
}

// Pass and Fail print a line with its mark.
func (u *UI) Pass(text string) { u.Line(u.Green("✓"), " ", text) }
func (u *UI) Fail(text string) { u.Line(u.Red("✗"), " ", text) }

// Status prints the one-line mark: $? 1 while broken, $? 0 once solved.
func (u *UI) Status(solved bool, text, note string) {
	mark := u.Red("$? 1")
	if solved {
		mark = u.Green("$? 0")
	}
	line := mark + "  " + u.Bold(text)
	if note != "" {
		line += "  " + u.Dim(note)
	}
	u.Line(line)
}

var (
	boldText = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	codeText = regexp.MustCompile("`([^`]+)`")
	linkText = regexp.MustCompile(`\[([^\]]+)\]\((https://[^)\s]+)\)`)
)

// Markdown prints a document: paragraphs, lists, code blocks, bold, code and
// links.
func (u *UI) Markdown(text string) {
	var paragraph []string
	flush := func() {
		if len(paragraph) > 0 {
			u.wrap(strings.Join(paragraph, " "), "", "")
			paragraph = nil
		}
	}
	inCode := false
	for line := range strings.SplitSeq(Clean(text), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "```"):
			flush()
			inCode = !inCode
		case inCode:
			u.Line("  ", u.Yellow(line))
		case trimmed == "":
			flush()
			u.Line()
		case strings.HasPrefix(trimmed, "#"):
			flush()
			u.Line(u.Bold(strings.TrimSpace(strings.TrimLeft(trimmed, "#"))))
		case strings.HasPrefix(trimmed, "- "):
			flush()
			u.wrap(trimmed[2:], "- ", "  ")
		default:
			paragraph = append(paragraph, trimmed)
		}
	}
	flush()
}

// wrap prints a paragraph in lines that fit the terminal.
func (u *UI) wrap(text, first, rest string) {
	text = linkText.ReplaceAllString(text, "$1 ($2)")
	line, width, indent := first, utf8.RuneCountInString(first), first
	var lines []string
	for _, word := range strings.Fields(text) {
		size := utf8.RuneCountInString(strings.NewReplacer("**", "", "`", "").Replace(word))
		if line != indent && width+1+size > u.Width {
			lines = append(lines, line)
			line, width, indent = rest, utf8.RuneCountInString(rest), rest
		}
		if line != indent {
			line += " "
			width++
		}
		line += word
		width += size
	}
	lines = append(lines, line)

	// Styles are applied to the whole paragraph, since a style may span lines.
	out := strings.Join(lines, "\n")
	out = boldText.ReplaceAllStringFunc(out, func(s string) string {
		return u.eachLine(s[2:len(s)-2], u.Bold)
	})
	out = codeText.ReplaceAllStringFunc(out, func(s string) string {
		return u.eachLine(s[1:len(s)-1], u.Yellow)
	})
	u.Line(out)
}

func (u *UI) eachLine(s string, style func(string) string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = style(lines[i])
	}
	return strings.Join(lines, "\n")
}

// Confirm asks a question whose default answer is no. The accepted words are
// separated by spaces.
func (u *UI) Confirm(question, options, accepted string) bool {
	_, _ = fmt.Fprint(u.Out, u.Bold(question), " ", u.Dim(options), " ")
	answer, err := u.readLine()
	if err != nil {
		u.Line()
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	for word := range strings.FieldsSeq(accepted) {
		if answer == word {
			return true
		}
	}
	return false
}

// Select asks to choose one option and returns its position, or -1 when the
// input ends without a valid answer.
func (u *UI) Select(question, keysHelp, numberHelp string, options []string) (int, error) {
	u.Line(u.Bold(question))
	if u.Interactive && u.Color {
		return u.selectWithKeys(keysHelp, options)
	}
	for i, option := range options {
		u.Line("  ", strconv.Itoa(i+1), ". ", option)
	}
	_, _ = fmt.Fprint(u.Out, numberHelp, " ")
	answer, err := u.readLine()
	u.Line()
	if n, convErr := strconv.Atoi(strings.TrimSpace(answer)); convErr == nil && n >= 1 && n <= len(options) {
		return n - 1, nil
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return -1, err
	}
	return -1, nil
}

func (u *UI) selectWithKeys(help string, options []string) (int, error) {
	state, err := term.MakeRaw(u.Terminal)
	if err != nil {
		return -1, err
	}
	defer func() { _ = term.Restore(u.Terminal, state) }()

	// In raw mode a line break does not return to the first column.
	const newline = "\r\n"
	_, _ = fmt.Fprint(u.Out, u.Dim(help), newline, newline)
	selected := 0
	draw := func() {
		for i, option := range options {
			line := "  " + option
			if i == selected {
				line = u.Yellow("› " + option)
			}
			_, _ = fmt.Fprint(u.Out, "\r\x1b[K", line, newline)
		}
	}
	draw()
	for {
		key := make([]byte, 8)
		n, err := u.In.Read(key)
		if err != nil {
			return -1, err
		}
		switch string(key[:n]) {
		case "\x1b[A", "\x1bOA", "k":
			selected = (selected + len(options) - 1) % len(options)
		case "\x1b[B", "\x1bOB", "j":
			selected = (selected + 1) % len(options)
		case "\r", "\n":
			_, _ = fmt.Fprint(u.Out, newline)
			return selected, nil
		case "\x03", "\x04", "\x1b":
			return -1, ErrCancelled
		}
		_, _ = fmt.Fprintf(u.Out, "\x1b[%dA", len(options))
		draw()
	}
}

// readLine reads up to a line break. The read itself cannot be interrupted, so
// it is left behind when the question is cancelled.
func (u *UI) readLine() (string, error) {
	type answer struct {
		line string
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		line, err := u.readBytes()
		done <- answer{line, err}
	}()
	select {
	case a := <-done:
		return a.line, a.err
	case <-u.Cancel:
		return "", ErrCancelled
	}
}

// readBytes does not take more input than it needs.
func (u *UI) readBytes() (string, error) {
	var line []byte
	buffer := make([]byte, 1)
	for len(line) < 1024 {
		n, err := u.In.Read(buffer)
		if n == 1 {
			if buffer[0] == '\n' {
				return string(line), nil
			}
			line = append(line, buffer[0])
		}
		if err != nil {
			return string(line), err
		}
	}
	return string(line), nil
}
