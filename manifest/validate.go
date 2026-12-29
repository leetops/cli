package manifest

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits of the manifest texts, in characters.
const (
	maxTitle    = 80
	maxCategory = 30
	maxName     = 100
	maxHint     = 500
	maxOption   = 120
	maxPath     = 200
	maxContains = 200
	maxArgument = 2000
)

// Limits of the manifest lists.
const (
	maxPorts     = 10
	maxChecks    = 20
	maxHints     = 10
	maxOptions   = 8
	maxArguments = 32
	maxMinutes   = 600
)

var (
	identifierPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	authorPattern     = regexp.MustCompile(`^[A-Za-z0-9]+(-[A-Za-z0-9]+)*$`)
	pathPattern       = regexp.MustCompile(`^/[!-~]*$`)
)

// Validate checks the rules of the JSON schema, and also that check names are
// unique and that http and tcp checks use ports listed in Ports. It reports
// every problem found, one per line.
func (m *Manifest) Validate() error {
	var errs []error
	fail := func(field, format string, args ...any) {
		errs = append(errs, fmt.Errorf("%s: %s", field, fmt.Sprintf(format, args...)))
	}

	if m.SchemaVersion < 1 || m.SchemaVersion > SchemaVersion {
		fail("schema_version", "must be between 1 and %d", SchemaVersion)
	}
	if m.Environment != "" && m.Environment != Kubernetes {
		fail("environment", "must be %s, or be left out", Kubernetes)
	} else if m.Environment != "" && m.SchemaVersion == 1 {
		fail("environment", "needs schema_version 2")
	}
	text := func(field, value string, limit int) {
		if problem := textProblem(value, limit); problem != "" {
			fail(field, "%s", problem)
		}
	}
	text("title", m.Title, maxTitle)
	if !identifierPattern.MatchString(m.Category) || len(m.Category) > maxCategory {
		fail("category", "must use lowercase letters, digits and single hyphens, up to %d characters", maxCategory)
	}
	switch m.Difficulty {
	case Easy, Medium, Hard:
	default:
		fail("difficulty", "must be easy, medium or hard")
	}
	if m.EstimatedMinutes < 1 || m.EstimatedMinutes > maxMinutes {
		fail("estimated_minutes", "must be between 1 and %d", maxMinutes)
	}
	if m.Author != "" && (!authorPattern.MatchString(m.Author) || len(m.Author) > 39) {
		fail("author", "must be a GitHub user name")
	}
	if len(m.Ports) > maxPorts {
		fail("ports", "must have at most %d ports", maxPorts)
	}
	for i, port := range m.Ports {
		field := fmt.Sprintf("ports[%d]", i)
		if !isPort(port) {
			fail(field, "must be between 1 and 65535")
		} else if slices.Contains(m.Ports[:i], port) {
			fail(field, "port %d is repeated", port)
		}
	}

	if len(m.Checks) == 0 {
		fail("checks", "must have at least one check")
	} else if len(m.Checks) > maxChecks {
		fail("checks", "must have at most %d checks", maxChecks)
	}
	names := make(map[string]bool)
	for i, c := range m.Checks {
		field := fmt.Sprintf("checks[%d]", i)
		text(field+".name", c.Name, maxName)
		if c.Name != "" && names[c.Name] {
			fail(field+".name", "%q is repeated", c.Name)
		}
		names[c.Name] = true
		m.validateCheck(c, field, fail)
	}

	if len(m.Hints) == 0 {
		fail("hints", "must have at least one hint")
	} else if len(m.Hints) > maxHints {
		fail("hints", "must have at most %d hints", maxHints)
	}
	for i, hint := range m.Hints {
		text(fmt.Sprintf("hints[%d]", i), hint, maxHint)
	}

	if n := len(m.RootCause.Options); n < 2 || n > maxOptions {
		fail("root_cause.options", "must have between 2 and %d options", maxOptions)
	}
	for _, id := range slices.Sorted(maps.Keys(m.RootCause.Options)) {
		if !identifierPattern.MatchString(id) || len(id) > maxCategory {
			fail("root_cause.options", "%q must use lowercase letters, digits and single hyphens, up to %d characters", id, maxCategory)
			continue
		}
		text("root_cause.options."+id, m.RootCause.Options[id], maxOption)
	}
	if _, ok := m.RootCause.Options[m.RootCause.Answer]; !ok {
		fail("root_cause.answer", "must be one of the options")
	}
	return errors.Join(errs...)
}

func (m *Manifest) validateCheck(c Check, field string, fail func(string, string, ...any)) {
	checkPort := func(field string, port int) {
		if !isPort(port) {
			fail(field, "must be between 1 and 65535")
		} else if !slices.Contains(m.Ports, port) {
			fail(field, "port %d is not listed in ports", port)
		}
	}

	kinds := 0
	if c.HTTP != nil {
		kinds++
		checkPort(field+".http.port", c.HTTP.Port)
		if !pathPattern.MatchString(c.HTTP.Path) || len(c.HTTP.Path) > maxPath {
			fail(field+".http.path", "must start with /, without spaces, up to %d characters", maxPath)
		}
		if c.HTTP.Contains != "" {
			if problem := textProblem(c.HTTP.Contains, maxContains); problem != "" {
				fail(field+".http.contains", "%s", problem)
			}
		}
		if c.HTTP.Status < 100 || c.HTTP.Status > 599 {
			fail(field+".http.status", "must be between 100 and 599")
		}
	}
	if c.TCP != nil {
		kinds++
		checkPort(field+".tcp.port", c.TCP.Port)
	}
	if c.Exec != nil {
		kinds++
		if len(c.Exec.Command) == 0 {
			fail(field+".exec.command", "must not be empty")
		} else if len(c.Exec.Command) > maxArguments {
			fail(field+".exec.command", "must have at most %d arguments", maxArguments)
		}
		for i, arg := range c.Exec.Command {
			// Scripts may span several lines.
			if problem := textProblem(strings.NewReplacer("\n", " ", "\t", " ").Replace(arg), maxArgument); problem != "" {
				fail(fmt.Sprintf("%s.exec.command[%d]", field, i), "%s", problem)
			}
		}
	}
	if kinds != 1 {
		fail(field, "must have exactly one of http, tcp or exec")
	}
}

// textProblem describes what is wrong with a one-line text, or returns "".
func textProblem(s string, limit int) string {
	switch {
	case strings.TrimSpace(s) == "":
		return "must not be empty"
	case utf8.RuneCountInString(s) > limit:
		return fmt.Sprintf("must have at most %d characters", limit)
	case strings.ContainsFunc(s, IsControl):
		return "must not contain line breaks or control characters"
	}
	return ""
}

// IsControl reports whether r could change how a terminal shows the text
// around it: control characters, line separators and characters that reorder
// text.
func IsControl(r rune) bool {
	return unicode.IsControl(r) ||
		r == '\u061c' || r == '\u200e' || r == '\u200f' ||
		(r >= '\u2028' && r <= '\u202e') ||
		(r >= '\u2066' && r <= '\u2069')
}

func isPort(n int) bool {
	return n >= 1 && n <= 65535
}
