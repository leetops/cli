package manifest

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var (
	idPattern       = regexp.MustCompile(`^[0-9]{4}$`)
	categoryPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

// Validate checks the rules of the JSON schema, and also that check names are
// unique and that http and tcp checks use ports listed in Ports. It reports
// every problem found, one per line.
func (m *Manifest) Validate() error {
	var errs []error
	fail := func(field, format string, args ...any) {
		errs = append(errs, fmt.Errorf("%s: %s", field, fmt.Sprintf(format, args...)))
	}

	if m.SchemaVersion != SchemaVersion {
		fail("schema_version", "must be %d", SchemaVersion)
	}
	if !idPattern.MatchString(m.ID) {
		fail("id", "must have four digits, for example \"0001\"")
	}
	if isBlank(m.Title) {
		fail("title", "must not be empty")
	}
	if !categoryPattern.MatchString(m.Category) {
		fail("category", "must use lowercase letters, digits and single hyphens")
	}
	switch m.Difficulty {
	case Easy, Medium, Hard:
	default:
		fail("difficulty", "must be easy, medium or hard")
	}
	if m.EstimatedMinutes < 1 {
		fail("estimated_minutes", "must be at least 1")
	}
	if m.Image == "" || strings.ContainsFunc(m.Image, unicode.IsSpace) {
		fail("image", "must be an image reference without spaces")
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
	}
	names := make(map[string]bool)
	for i, c := range m.Checks {
		field := fmt.Sprintf("checks[%d]", i)
		if isBlank(c.Name) {
			fail(field+".name", "must not be empty")
		} else if names[c.Name] {
			fail(field+".name", "%q is repeated", c.Name)
		}
		names[c.Name] = true
		m.validateCheck(c, field, fail)
	}

	if len(m.Hints) == 0 {
		fail("hints", "must have at least one hint")
	}
	for i, hint := range m.Hints {
		if isBlank(hint) {
			fail(fmt.Sprintf("hints[%d]", i), "must not be empty")
		}
	}
	if isBlank(m.RootCause) {
		fail("root_cause", "must not be empty")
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
		if !strings.HasPrefix(c.HTTP.Path, "/") {
			fail(field+".http.path", "must start with /")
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
		}
		for i, arg := range c.Exec.Command {
			if isBlank(arg) {
				fail(fmt.Sprintf("%s.exec.command[%d]", field, i), "must not be empty")
			}
		}
	}
	if kinds != 1 {
		fail(field, "must have exactly one of http, tcp or exec")
	}
}

func isBlank(s string) bool {
	return strings.TrimSpace(s) == ""
}

func isPort(n int) bool {
	return n >= 1 && n <= 65535
}
