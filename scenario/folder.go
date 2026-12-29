// Package scenario reads scenario folders and the files generated from them
// when they are published.
package scenario

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/leetops/cli/manifest"
)

// Limits of a scenario folder.
const (
	MaxFiles        = 50
	MaxFolderSize   = 1 << 20
	maxDocumentSize = 20 << 10
)

// Files with a fixed name.
const (
	ManifestFile   = "scenario.yaml"
	BriefFile      = "brief.md"
	PostmortemFile = "postmortem.md"
	DockerFile     = "Dockerfile"
	BreakFile      = "break.sh"
	SolutionFile   = "solution.sh"
)

var (
	required = []string{ManifestFile, BriefFile, PostmortemFile, DockerFile, SolutionFile}

	// languages are the translations that a scenario can have.
	languages = []string{"es"}

	// private files never reach the image, where the player could read them.
	private = []string{
		ManifestFile, "scenario.es.yaml",
		BriefFile, "brief.es.md",
		PostmortemFile, "postmortem.es.md",
		SolutionFile,
	}

	slugPattern     = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	fileNamePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)
)

// Folder is a scenario as its author writes it.
type Folder struct {
	Slug       string
	Manifest   *manifest.Manifest
	Brief      string
	Postmortem string
	Solution   []byte

	// Translations holds the texts in other languages, by language code.
	Translations map[string]Translation

	// Build holds the files sent to Docker, by slash-separated path. It leaves
	// out the solution and the documents.
	Build map[string][]byte
}

// CheckSlug reports whether a folder name can identify a scenario.
func CheckSlug(slug string) error {
	if len(slug) < 3 || len(slug) > 60 || !slugPattern.MatchString(slug) {
		return fmt.Errorf("folder name %q: must have 3 to 60 lowercase letters, digits and single hyphens", slug)
	}
	return nil
}

// Load reads a scenario folder and checks the format of every file. It runs
// nothing from the folder.
func Load(dir string) (*Folder, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	f := &Folder{Slug: filepath.Base(dir), Build: make(map[string][]byte)}
	if err := CheckSlug(f.Slug); err != nil {
		return nil, err
	}
	files, err := readFiles(dir)
	if err != nil {
		return nil, err
	}

	var errs []error
	for _, name := range required {
		if _, ok := files[name]; !ok {
			errs = append(errs, fmt.Errorf("%s: missing file", name))
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	if f.Manifest, err = manifest.ParseYAML(files[ManifestFile]); err != nil {
		errs = append(errs, fmt.Errorf("%s: %w", ManifestFile, err))
	}
	f.Brief = strings.TrimSpace(string(files[BriefFile]))
	f.Postmortem = strings.TrimSpace(string(files[PostmortemFile]))
	errs = append(errs, checkDocument(BriefFile, f.Brief), checkDocument(PostmortemFile, f.Postmortem))

	if f.Manifest != nil {
		if f.Translations, err = readTranslations(files, f.Manifest); err != nil {
			errs = append(errs, err)
		}
	}

	if f.Manifest != nil && f.Manifest.Environment == manifest.Kubernetes && !hasManifests(files) {
		errs = append(errs, errors.New("manifests: must have at least one .yaml file for Kubernetes"))
	}

	f.Solution = files[SolutionFile]
	for name, data := range files {
		if !slices.Contains(private, name) {
			f.Build[name] = data
		}
	}
	errs = append(errs, checkDockerfile(string(files[DockerFile]), f.Build))
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return f, nil
}

func hasManifests(files map[string][]byte) bool {
	for name := range files {
		if ok, _ := path.Match("manifests/*.yaml", name); ok {
			return true
		}
	}
	return false
}

// readTranslations reads the languages of a folder. A translation is optional,
// but it must be complete.
func readTranslations(files map[string][]byte, m *manifest.Manifest) (map[string]Translation, error) {
	var out map[string]Translation
	var errs []error
	for _, language := range languages {
		names := []string{"scenario." + language + ".yaml", "brief." + language + ".md", "postmortem." + language + ".md"}
		missing := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return files[name] != nil })
		if len(missing) == len(names) {
			continue
		}
		if len(missing) > 0 {
			errs = append(errs, fmt.Errorf("%s: missing file, the translation is not complete", strings.Join(missing, ", ")))
			continue
		}
		texts, err := manifest.ParseTranslationYAML(files[names[0]], m)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", names[0], err))
			continue
		}
		t := Translation{
			Translation: *texts,
			Brief:       strings.TrimSpace(string(files[names[1]])),
			Postmortem:  strings.TrimSpace(string(files[names[2]])),
		}
		errs = append(errs, checkDocument(names[1], t.Brief), checkDocument(names[2], t.Postmortem))
		if out == nil {
			out = make(map[string]Translation)
		}
		out[language] = t
	}
	return out, errors.Join(errs...)
}

func readFiles(dir string) (map[string][]byte, error) {
	files := make(map[string][]byte)
	size := int64(0)
	err := filepath.WalkDir(dir, func(file string, entry fs.DirEntry, err error) error {
		if err != nil || file == dir {
			return err
		}
		rel, err := filepath.Rel(dir, file)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		if !fileNamePattern.MatchString(entry.Name()) {
			return fmt.Errorf("%q: file names use only letters, digits, dots, hyphens and underscores", name)
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("%s: only regular files are allowed, not links", name)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if size += info.Size(); size > MaxFolderSize {
			return fmt.Errorf("the folder is larger than %d MB", MaxFolderSize>>20)
		}
		if len(files) == MaxFiles {
			return fmt.Errorf("the folder has more than %d files", MaxFiles)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), "\r\n") {
			return fmt.Errorf("%s: use Unix line breaks (LF), not Windows ones (CRLF)", name)
		}
		if !isText(data) {
			return fmt.Errorf("%s: only UTF-8 text files are allowed, without control characters", name)
		}
		files[name] = data
		return nil
	})
	return files, err
}

func isText(data []byte) bool {
	return utf8.Valid(data) && !strings.ContainsFunc(string(data), func(r rune) bool {
		return r != '\n' && r != '\t' && manifest.IsControl(r)
	})
}

func checkDocument(name, text string) error {
	switch {
	case text == "":
		return fmt.Errorf("%s: must not be empty", name)
	case len(text) > maxDocumentSize:
		return fmt.Errorf("%s: must not be larger than %d KB", name, maxDocumentSize>>10)
	case !isText([]byte(text)):
		return fmt.Errorf("%s: must not contain control characters", name)
	}
	return nil
}
