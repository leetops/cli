package manifest

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseJSONValid(t *testing.T) {
	files, err := filepath.Glob("testdata/valid/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no valid fixtures: %v", err)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			if _, err := ParseJSON(readFile(t, file)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestParseJSONFields(t *testing.T) {
	m, err := ParseJSON(readFile(t, "testdata/valid/all-checks.json"))
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "0001" || m.Difficulty != Easy || len(m.Checks) != 3 {
		t.Errorf("unexpected manifest: %+v", m)
	}
	if h := m.Checks[0].HTTP; h == nil || *h != (HTTPCheck{Port: 80, Path: "/", Status: 200, Contains: "ok"}) {
		t.Errorf("unexpected http check: %+v", h)
	}
}

// Each case replaces text in a valid manifest.
func TestParseJSONInvalid(t *testing.T) {
	cases := []struct {
		name, old, new, want string
	}{
		{"schema version", `"schema_version": 1`, `"schema_version": 2`, "schema_version: must be 1"},
		{"numeric id", `"id": "0001"`, `"id": 1`, "/id"},
		{"short id", `"0001"`, `"1"`, "id: must have four digits"},
		{"blank title", `"nginx no arranca"`, `" "`, "title: must not be empty"},
		{"category", `"linux"`, `"Linux Web"`, "category: must use lowercase"},
		{"difficulty", `"easy"`, `"trivial"`, "difficulty: must be"},
		{"minutes", `"estimated_minutes": 15`, `"estimated_minutes": 0`, "estimated_minutes: must be at least 1"},
		{"image", `:latest"`, `: latest"`, "image: must be"},
		{"port range", `"ports": [80]`, `"ports": [80, 70000]`, "ports[1]: must be between"},
		{"repeated port", `"ports": [80]`, `"ports": [80, 80]`, "ports[1]: port 80 is repeated"},
		{"undeclared port", `"ports": [80]`, `"ports": [81]`, "checks[1].tcp.port: port 80 is not listed"},
		{"repeated check name", `"port open"`, `"home page"`, `checks[1].name: "home page" is repeated`},
		{"two kinds", `"tcp": { "port": 80 }`, `"tcp": { "port": 80 }, "exec": { "command": ["true"] }`, "checks[1]: must have exactly one"},
		{"no kind", `, "tcp": { "port": 80 }`, ``, "checks[1]: must have exactly one"},
		{"http path", `"path": "/"`, `"path": "health"`, "checks[0].http.path: must start with /"},
		{"http status", `"status": 200`, `"status": 20`, "checks[0].http.status: must be between"},
		{"empty command", `["nginx", "-t"]`, `[]`, "checks[2].exec.command: must not be empty"},
		{"blank argument", `"-t"`, `""`, "checks[2].exec.command[1]: must not be empty"},
		{"no hints", `["Revisa los registros del servicio."]`, `[]`, "hints: must have at least one"},
		{"missing root cause", `,
  "root_cause": "La configuración tiene un error de sintaxis."`, ``, "root_cause: must not be empty"},
		{"unknown field", `"category"`, `"author": "x", "category"`, "author"},
		{"field name case", `"title"`, `"Title"`, "Title"},
		{"duplicate field", `"category"`, `"id": "0002", "category"`, "duplicate"},
		{"null", `"ports": [80]`, `"ports": null`, `null is not allowed at "/ports"`},
	}
	valid := string(readFile(t, "testdata/valid/all-checks.json"))
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if strings.Count(valid, tc.old) != 1 {
				t.Fatalf("%q must appear once in the fixture", tc.old)
			}
			_, err := ParseJSON([]byte(strings.Replace(valid, tc.old, tc.new, 1)))
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not contain %q", err, tc.want)
			}
		})
	}
}

func TestValidateReportsEveryProblem(t *testing.T) {
	err := (&Manifest{}).Validate()
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, field := range []string{"schema_version", "id", "title", "category", "difficulty", "estimated_minutes", "image", "checks", "hints", "root_cause"} {
		if !strings.Contains(err.Error(), field+": ") {
			t.Errorf("no error reported for %s", field)
		}
	}
}

func TestSchemaIsValidJSON(t *testing.T) {
	var v map[string]any
	if err := json.Unmarshal(Schema(), &v); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
