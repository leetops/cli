package scenario

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/leetops/cli/manifest"
)

// Published is a scenario as programs read it: the manifest, the documents and
// what the publish workflow assigned.
type Published struct {
	ID    string `json:"id"`
	Slug  string `json:"slug"`
	Image string `json:"image"`

	// ClusterImage runs with privileges, so it is always an image of LeetOps.
	ClusterImage string `json:"cluster_image,omitempty"`
	manifest.Manifest
	Brief        string                 `json:"brief"`
	Postmortem   string                 `json:"postmortem"`
	Languages    []string               `json:"languages"`
	Translations map[string]Translation `json:"translations,omitempty"`
}

// Translation holds every text of a scenario in another language.
type Translation struct {
	manifest.Translation
	Brief      string `json:"brief"`
	Postmortem string `json:"postmortem"`
}

// ClusterImage is the cluster for the folders of this computer.
const ClusterImage = "ghcr.io/leetops/base-kubernetes:cluster-1"

// Publish joins a folder with what the publisher assigns to it. The publisher
// replaces the cluster image with its digest.
func Publish(f *Folder, id, image string) *Published {
	p := &Published{
		ID: id, Slug: f.Slug, Image: image, Manifest: *f.Manifest, Brief: f.Brief, Postmortem: f.Postmortem,
		Languages:    append([]string{"en"}, slices.Sorted(maps.Keys(f.Translations))...),
		Translations: f.Translations,
	}
	if p.Environment == manifest.Kubernetes {
		p.ClusterImage = ClusterImage
	}
	return p
}

// In returns the scenario with the texts of a language, or itself if it is not
// translated.
func (p *Published) In(language string) *Published {
	t, ok := p.Translations[language]
	if !ok {
		return p
	}
	c := *p
	c.Manifest = *p.Translated(&t.Translation)
	c.Brief, c.Postmortem = t.Brief, t.Postmortem
	return &c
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

	// Titles has the title in the other languages.
	Titles map[string]string `json:"titles,omitempty"`
}

// TitleIn returns the title in a language, or the English one.
func (e Entry) TitleIn(language string) string {
	if title, ok := e.Titles[language]; ok {
		return title
	}
	return e.Title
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

	clusterPattern = regexp.MustCompile(`^ghcr\.io/leetops/base-kubernetes@sha256:[0-9a-f]{64}$`)
)

// IsID reports whether s is a scenario number.
func IsID(s string) bool { return idPattern.MatchString(s) }

// LocalImage is the name of an image built from a folder on this computer.
func LocalImage(slug string) string { return "leetops-local/" + slug + ":latest" }

// IsLocalImage reports whether an image was built on this computer.
func IsLocalImage(image string) bool { return strings.HasPrefix(image, "leetops-local/") }

// Entry returns the summary of the scenario.
func (p *Published) Entry() Entry {
	var titles map[string]string
	for language, t := range p.Translations {
		if titles == nil {
			titles = make(map[string]string)
		}
		titles[language] = t.Title
	}
	return Entry{p.ID, p.Slug, p.Title, p.Category, p.Difficulty, p.EstimatedMinutes, p.Languages, titles}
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
	switch {
	case p.Environment != manifest.Kubernetes:
		if p.ClusterImage != "" {
			errs = append(errs, errors.New("cluster_image: only Kubernetes scenarios have it"))
		}
	case !clusterPattern.MatchString(p.ClusterImage) && (p.ClusterImage != ClusterImage || !IsLocalImage(p.Image)):
		errs = append(errs, errors.New("cluster_image: must be the LeetOps cluster with its digest"))
	}
	errs = append(errs, p.Manifest.Validate(), checkDocument("brief", p.Brief), checkDocument("postmortem", p.Postmortem))
	if want := append([]string{"en"}, slices.Sorted(maps.Keys(p.Translations))...); !slices.Equal(p.Languages, want) {
		errs = append(errs, errors.New("languages: must be en and then the translations"))
	}
	for _, language := range slices.Sorted(maps.Keys(p.Translations)) {
		t, field := p.Translations[language], "translations."+language
		if !languagePattern.MatchString(language) {
			errs = append(errs, fmt.Errorf("translations: %q is not a language code", language))
			continue
		}
		if err := t.Validate(&p.Manifest); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", field, err))
		}
		errs = append(errs, checkDocument(field+".brief", t.Brief), checkDocument(field+".postmortem", t.Postmortem))
	}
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
		if !IsID(e.ID) || seen[e.ID] || CheckSlug(e.Slug) != nil || !goodTitles(e) {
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

func goodTitles(e Entry) bool {
	for _, title := range append(slices.Collect(maps.Values(e.Titles)), e.Title) {
		if title == "" || strings.ContainsFunc(title, manifest.IsControl) {
			return false
		}
	}
	return true
}

// Encode writes v as indented JSON that is the same on every run.
func Encode(v any) ([]byte, error) {
	data, err := json.Marshal(v, json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
