package manifest

import (
	"strings"
	"testing"
)

func TestParseYAML(t *testing.T) {
	m, err := ParseYAML(readFile(t, "testdata/valid/uploads.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "Uploads fail after a deploy" || len(m.Checks) != 2 || m.RootCause.Answer != "wrong-owner" {
		t.Errorf("unexpected manifest: %+v", m)
	}
}

// Each case replaces text in a valid manifest.
func TestParseYAMLHostile(t *testing.T) {
	cases := []struct {
		name, old, new, want string
	}{
		{"anchor", "category: linux", "category: &a linux", "anchors are not allowed"},
		{"anchor on a key", "category:", "&a category:", "keys must be plain text"},
		{"alias", "category: linux", "category: *a", "unknown anchor"},
		{"anchor and alias", "title: Uploads fail after a deploy\ncategory: linux", "title: &a x\ncategory: *a", "anchors are not allowed"},
		{"tag", "category: linux", "category: !!binary bGludXg=", "tags are not allowed"},
		{"custom tag", "category: linux", "category: !exec linux", "tags are not allowed"},
		{"duplicate key", "category: linux", "category: linux\ncategory: web", `duplicate key "category"`},
		{"merge key", "category: linux", "<<: {category: linux}", "keys must be plain text"},
		{"second document", "schema_version: 1", "schema_version: 1\n---\nx: 1", "single YAML document"},
		{"number as text", "category: linux", "category: 10", "/category"},
		{"boolean", "category: linux", "category: true", "quote it"},
		{"float", "estimated_minutes: 10", "estimated_minutes: 1.5", "not supported"},
		{"huge number", "estimated_minutes: 10", "estimated_minutes: 99999999999999999999", "not"},
		{"missing value", "category: linux", "category:", "value is missing"},
		{"escape sequence", "title: Uploads fail after a deploy", `title: "\e[2J"`, "control characters"},
		{"unknown field", "category: linux", "category: linux\nprivileged: 1", "privileged"},
		{"number from the author", "category: linux", "category: linux\nid: '0001'", "id"},
	}
	valid := string(readFile(t, "testdata/valid/uploads.yaml"))
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if strings.Count(valid, tc.old) != 1 {
				t.Fatalf("%q must appear once in the fixture", tc.old)
			}
			_, err := ParseYAML([]byte(strings.Replace(valid, tc.old, tc.new, 1)))
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not contain %q", err, tc.want)
			}
		})
	}
}

func TestParseYAMLWholeFile(t *testing.T) {
	cases := []struct{ name, data, want string }{
		{"empty", "", "empty"},
		{"only a comment", "# nothing", ""},
		{"list", "- a", "decode manifest"},
		{"too large", strings.Repeat("#", MaxYAMLSize+1), "larger than"},
		{"deep nesting", strings.Repeat("[", 60000), ""},
		{"invalid text", "title: \xff", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseYAML([]byte(tc.data))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got error %v, want %q", err, tc.want)
			}
		})
	}
}

func FuzzParseYAML(f *testing.F) {
	f.Add([]byte("title: x"))
	f.Add([]byte("a: &a [*a]"))
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := ParseYAML(data)
		if (m == nil) == (err == nil) {
			t.Error("must return either a manifest or an error")
		}
	})
}
