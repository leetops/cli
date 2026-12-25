// Package i18n looks up user-facing texts by key.
package i18n

import (
	"encoding/json/v2"
	"fmt"
	"io/fs"
	"strings"

	"github.com/leetops/cli/locales"
)

// Fallback is the source language. Texts missing in another one use it.
const Fallback = "en"

// Texts is the catalog of one language.
type Texts struct {
	language string
	texts    map[string]string
	fallback map[string]string
}

// Load returns the texts of a language, or the English ones if it is unknown.
func Load(language string) (*Texts, error) {
	return load(locales.FS, language)
}

func load(files fs.FS, language string) (*Texts, error) {
	fallback, err := read(files, Fallback)
	if err != nil {
		return nil, err
	}
	t := &Texts{language: Fallback, texts: fallback, fallback: fallback}
	available, err := fs.Glob(files, "*.json")
	if err != nil {
		return nil, err
	}
	for _, name := range available {
		if language != Fallback && name == language+".json" {
			if t.texts, err = read(files, language); err != nil {
				return nil, err
			}
			t.language = language
		}
	}
	return t, nil
}

func read(files fs.FS, language string) (map[string]string, error) {
	data, err := fs.ReadFile(files, language+".json")
	if err != nil {
		return nil, err
	}
	var texts map[string]string
	if err := json.Unmarshal(data, &texts); err != nil {
		return nil, fmt.Errorf("read language %s: %w", language, err)
	}
	return texts, nil
}

// Language is the code of the language in use.
func (t *Texts) Language() string { return t.language }

// T returns the text of a key. The arguments are pairs of a placeholder name
// and its value.
func (t *Texts) T(key string, args ...any) string {
	text, ok := t.texts[key]
	if !ok {
		if text, ok = t.fallback[key]; !ok {
			return key
		}
	}
	if len(args) == 0 {
		return text
	}
	pairs := make([]string, len(args))
	for i, arg := range args {
		if pairs[i] = fmt.Sprint(arg); i%2 == 0 {
			pairs[i] = "{" + pairs[i] + "}"
		}
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

// Count returns the singular or plural text of a key, with the placeholder
// {count}.
func (t *Texts) Count(key string, n int) string {
	if n == 1 {
		return t.T(key+".one", "count", n)
	}
	return t.T(key+".other", "count", n)
}
