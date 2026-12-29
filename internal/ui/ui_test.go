package ui

import (
	"bytes"
	"strings"
	"testing"
)

func plain(input string) (*UI, *bytes.Buffer) {
	out := new(bytes.Buffer)
	return &UI{In: strings.NewReader(input), Out: out, Width: 30}, out
}

func TestMarkdown(t *testing.T) {
	u, out := plain("")
	u.Markdown("# Title\n\nSome **bold words that span** two lines with `code here`.\nSame paragraph.\n\n- item one that is long enough to wrap\n- [docs](https://example.com)\n\n```\nraw  text\n```\n\x1b[2J")
	want := `Title

Some bold words that span two
lines with code here. Same
paragraph.

- item one that is long enough
  to wrap
- docs (https://example.com)

  raw  text
[2J
`
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestMarkdownStylesDoNotCrossLines(t *testing.T) {
	u, out := plain("")
	u.Color = true
	u.Markdown("Some **bold words that span two** lines")
	for line := range strings.SplitSeq(strings.TrimSpace(out.String()), "\n") {
		if strings.Count(line, "\x1b[1m") != strings.Count(line, "\x1b[0m") {
			t.Errorf("style left open in %q", line)
		}
	}
}

func TestClean(t *testing.T) {
	if got := Clean("a\x1b[31mb\u202ec\r\nd\u009b"); got != "a[31mbc\nd" {
		t.Errorf("got %q", got)
	}
}

func TestConfirm(t *testing.T) {
	for input, want := range map[string]bool{"y\n": true, "YES\n": true, "\n": false, "n\n": false, "": false, "yep\n": false} {
		u, _ := plain(input)
		if got := u.Confirm("Sure?", "y/N", "y yes"); got != want {
			t.Errorf("%q: got %v", input, got)
		}
	}
}

func TestSelectByNumber(t *testing.T) {
	for input, want := range map[string]int{"2\n": 1, "2": 1, "0\n": -1, "3\n": -1, "x\n": -1, "": -1} {
		u, _ := plain(input)
		if got, err := u.Select("Why?", "", "Number:", []string{"a", "b"}); err != nil || got != want {
			t.Errorf("%q: got %d, %v", input, got, err)
		}
	}
}

func TestQuestionsCanBeCancelled(t *testing.T) {
	cancel := make(chan struct{})
	close(cancel)
	u := &UI{In: blocked{}, Out: new(bytes.Buffer), Cancel: cancel}
	if u.Confirm("Sure?", "y/N", "y") {
		t.Error("a cancelled question must mean no")
	}
}

type blocked struct{}

func (blocked) Read([]byte) (int, error) { select {} }
