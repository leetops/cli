package scenario

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/leetops/cli/manifest"
)

// Published is a scenario as programs read it: the manifest, the documents and
// what the publish workflow assigned.
type Published struct {
	ID    string `json:"id"`
	Slug  string `json:"slug"`
	Image string `json:"image"`
	manifest.Manifest
	Brief      string   `json:"brief"`
	Postmortem string   `json:"postmortem"`
	Languages  []string `json:"languages"`
}

// Entry is the summary of a scenario in the index.
type Entry struct {
	ID               string              `json:"id"`
	Slug             string              `json:"slug"`
	Title            string              `json:"title"`
	Category         string              `json:"category"`
	Difficulty       manifest.Difficulty `json:"difficulty"`
	EstimatedMinutes int                 `json:"estimated_minutes"`
	Languages        []string            `json:"languages"`
}

// Index lists every published scenario.
type Index struct {
	Scenarios []Entry `json:"scenarios"`
}

var (
	idPattern       = regexp.MustCompile(`^[0-9]{4}$`)
	languagePattern = regexp.MustCompile(`^[a-z]{2}$`)

	// imagePattern accepts published images, by digest, and images built on this
	// computer, which are never downloaded.
	imagePattern = regexp.MustCompile(`^(ghcr\.io/leetops/[a-z0-9-]+@sha256:[0-9a-f]{64}|leetops-local/[a-z0-9-]+:latest)$`)
)

// IsID reports whether s is a scenario number.
func IsID(s string) bool { return idPattern.MatchString(s) }

// LocalImage is the name of an image built from a folder on this computer.
func LocalImage(slug string) string { return "leetops-local/" + slug + ":latest" }

// IsLocalImage reports whether an image was built on this computer.
func IsLocalImage(image string) bool { return strings.HasPrefix(image, "leetops-local/") }

// Entry returns the summary of the scenario.
func (p *Published) Entry() Entry {
	return Entry{p.ID, p.Slug, p.Title, p.Category, p.Difficulty, p.EstimatedMinutes, p.Languages}
}

// Validate checks everything, as if the publisher could not be trusted.
func (p *Published) Validate() error {
	var errs []error
	if !IsID(p.ID) {
		errs = append(errs, errors.New("id: must have four digits"))
	}
	if err := CheckSlug(p.Slug); err != nil {
		errs = append(errs, err)
	}
	if !imagePattern.MatchString(p.Image) {
		errs = append(errs, errors.New("image: must be a LeetOps image with its digest"))
	}
	errs = append(errs, checkLanguages(p.Languages), p.Manifest.Validate(),
		checkDocument("brief", p.Brief), checkDocument("postmortem", p.Postmortem))
	return errors.Join(errs...)
}

// ParsePublished decodes and validates a published scenario.
func ParsePublished(data []byte) (*Published, error) {
	if err := checkVersion(data); err != nil {
		return nil, err
	}
	var p Published
	if err := manifest.DecodeStrict(data, &p); err != nil {
		return nil, fmt.Errorf("decode scenario: %w", err)
	}
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("invalid scenario: %w", err)
	}
	return &p, nil
}

// checkVersion looks only at schema_version, because a newer format may have
// fields that this program does not know.
func checkVersion(data []byte) error {
	var v struct {
		SchemaVersion int `json:"schema_version"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return fmt.Errorf("decode scenario: %w", err)
	}
	if v.SchemaVersion > manifest.SchemaVersion {
		return manifest.ErrNewerSchema
	}
	return nil
}

// ParseIndex decodes and validates the index.
func ParseIndex(data []byte) (*Index, error) {
	var index Index
	if err := json.Unmarshal(data, &index); err != nil {
		return nil, fmt.Errorf("decode index: %w", err)
	}
	seen := make(map[string]bool)
	for i, e := range index.Scenarios {
		if !IsID(e.ID) || seen[e.ID] || CheckSlug(e.Slug) != nil || e.Title == "" || strings.ContainsFunc(e.Title, manifest.IsControl) {
			return nil, fmt.Errorf("invalid index: scenario %d", i+1)
		}
		switch e.Difficulty {
		case manifest.Easy, manifest.Medium, manifest.Hard:
		default:
			return nil, fmt.Errorf("invalid index: scenario %d", i+1)
		}
		seen[e.ID] = true
	}
	return &index, nil
}

// Encode writes v as indented JSON that is the same on every run.
func Encode(v any) ([]byte, error) {
	data, err := json.Marshal(v, json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func checkLanguages(languages []string) error {
	if len(languages) == 0 || languages[0] != "en" {
		return errors.New("languages: must start with en")
	}
	for _, l := range languages {
		if !languagePattern.MatchString(l) {
			return fmt.Errorf("languages: %q is not a language code", l)
		}
	}
	return nil
}
