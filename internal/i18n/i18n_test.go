package i18n

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

func TestTexts(t *testing.T) {
	files := fstest.MapFS{
		"en.json": {Data: []byte(`{"a":"Hello {name}","b":"Only English","n.one":"{count} hint","n.other":"{count} hints"}`)},
		"es.json": {Data: []byte(`{"a":"Hola {name}"}`)},
	}
	es, err := load(files, "es")
	if err != nil {
		t.Fatal(err)
	}
	fr, err := load(files, "../fr")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ got, want string }{
		{es.Language(), "es"},
		{es.T("a", "name", "{name}"), "Hola {name}"},
		{es.T("b"), "Only English"},
		{es.T("missing"), "missing"},
		{es.Count("n", 1), "1 hint"},
		{es.Count("n", 0), "0 hints"},
		{fr.Language(), "en"},
		{fr.T("a", "name", 3), "Hello 3"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
}

// Every key in the code must have a text, and every text must be used.
func TestKeysMatchCode(t *testing.T) {
	texts, err := Load(Fallback)
	if err != nil {
		t.Fatal(err)
	}
	var code strings.Builder
	err = filepath.WalkDir("..", func(path string, _ fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		data, err := os.ReadFile(path) //nolint:gosec // the code of this repository
		code.Write(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	source := code.String()

	prefixes := map[string]bool{"tagline": true}
	for key := range texts.texts {
		prefix, _, _ := strings.Cut(key, ".")
		prefixes[prefix] = true
		base := strings.TrimSuffix(key, ".one")
		if singular, ok := strings.CutSuffix(key, ".other"); ok && texts.texts[singular+".one"] != "" {
			base = singular
		}
		if !strings.Contains(source, `"`+base+`"`) && !strings.HasPrefix(key, "level.") {
			t.Errorf("the text %q is not used", key)
		}
	}
	for _, match := range regexp.MustCompile(`"([a-z]+)\.([a-z_]+)"`).FindAllStringSubmatch(source, -1) {
		key := match[1] + "." + match[2]
		if match[2] == "json" || !prefixes[match[1]] {
			continue
		}
		_, ok := texts.texts[key]
		_, plural := texts.texts[key+".other"]
		if !ok && !plural {
			t.Errorf("the key %q has no text", key)
		}
	}
}
