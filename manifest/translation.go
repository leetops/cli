package manifest

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

// Translation holds the texts of a manifest in another language. Checks and
// Hints follow the order of the manifest, and RootCause uses its identifiers.
type Translation struct {
	Title     string            `json:"title"`
	Checks    []string          `json:"checks"`
	Hints     []string          `json:"hints"`
	RootCause map[string]string `json:"root_cause"`
}

// ParseTranslationYAML decodes a translation and validates it against its
// manifest. It is as strict as ParseYAML.
func ParseTranslationYAML(data []byte, m *Manifest) (*Translation, error) {
	converted, err := yamlToJSON(data)
	if err != nil {
		return nil, fmt.Errorf("read translation: %w", err)
	}
	var t Translation
	if err := DecodeStrict(converted, &t); err != nil {
		return nil, fmt.Errorf("decode translation: %w", err)
	}
	if err := t.Validate(m); err != nil {
		return nil, fmt.Errorf("invalid translation: %w", err)
	}
	return &t, nil
}

// Validate checks that the translation covers every text of the manifest.
func (t *Translation) Validate(m *Manifest) error {
	var errs []error
	text := func(field, value string, limit int) {
		if problem := textProblem(value, limit); problem != "" {
			errs = append(errs, fmt.Errorf("%s: %s", field, problem))
		}
	}
	list := func(field string, values []string, want, limit int) {
		if len(values) != want {
			errs = append(errs, fmt.Errorf("%s: must have %d texts, like the manifest", field, want))
		}
		for i, value := range values {
			text(fmt.Sprintf("%s[%d]", field, i), value, limit)
		}
	}
	text("title", t.Title, maxTitle)
	list("checks", t.Checks, len(m.Checks), maxName)
	list("hints", t.Hints, len(m.Hints), maxHint)
	ids := slices.Sorted(maps.Keys(m.RootCause.Options))
	if !slices.Equal(slices.Sorted(maps.Keys(t.RootCause)), ids) {
		errs = append(errs, errors.New("root_cause: must have the same options as the manifest"))
		return errors.Join(errs...)
	}
	for _, id := range ids {
		text("root_cause."+id, t.RootCause[id], maxOption)
	}
	return errors.Join(errs...)
}

// Translated returns a copy of the manifest with other texts.
func (m *Manifest) Translated(t *Translation) *Manifest {
	c := *m
	c.Title = t.Title
	c.Hints = slices.Clone(t.Hints)
	c.Checks = slices.Clone(m.Checks)
	for i := range c.Checks {
		c.Checks[i].Name = t.Checks[i]
	}
	c.RootCause.Options = maps.Clone(t.RootCause)
	return &c
}
