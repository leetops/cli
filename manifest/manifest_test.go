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
	if m.RootCause.Answer != "bad-config" || m.Difficulty != Easy || len(m.Checks) != 3 {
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
		{"schema version", `"schema_version": 1`, `"schema_version": 0`, "schema_version: must be between 1 and 2"},
		{"newer schema", `"schema_version": 1`, `"schema_version": 3`, "newer schema_version"},
		{"number from the author", `"category"`, `"id": "0001", "category"`, "id"},
		{"image from the author", `"category"`, `"image": "x", "category"`, "image"},
		{"blank title", `"Nginx won’t start"`, `" "`, "title: must not be empty"},
		{"long title", `"Nginx won’t start"`, `"` + strings.Repeat("a", 81) + `"`, "title: must have at most 80"},
		{"escape sequence", `won’t start`, `\u001b[2J`, "title: must not contain line breaks or control"},
		{"reordered text", `won’t start`, `\u202e`, "title: must not contain line breaks or control"},
		{"category", `"linux"`, `"Linux Web"`, "category: must use lowercase"},
		{"difficulty", `"easy"`, `"trivial"`, "difficulty: must be"},
		{"minutes", `"estimated_minutes": 15`, `"estimated_minutes": 0`, "estimated_minutes: must be between"},
		{"author", `"octo-cat"`, `"octo cat"`, "author: must be a GitHub user name"},
		{"port range", `"ports": [80]`, `"ports": [80, 70000]`, "ports[1]: must be between"},
		{"repeated port", `"ports": [80]`, `"ports": [80, 80]`, "ports[1]: port 80 is repeated"},
		{"too many ports", `"ports": [80]`, `"ports": [80,1,2,3,4,5,6,7,8,9,10]`, "ports: must have at most"},
		{"undeclared port", `"ports": [80]`, `"ports": [81]`, "checks[1].tcp.port: port 80 is not listed"},
		{"repeated check name", `"port open"`, `"home page"`, `checks[1].name: "home page" is repeated`},
		{"two kinds", `"tcp": { "port": 80 }`, `"tcp": { "port": 80 }, "exec": { "command": ["true"] }`, "checks[1]: must have exactly one"},
		{"no kind", `, "tcp": { "port": 80 }`, ``, "checks[1]: must have exactly one"},
		{"http path", `"path": "/"`, `"path": "health"`, "checks[0].http.path: must start with /"},
		{"http path with a line break", `"path": "/"`, `"path": "/\r\nHost: x"`, "checks[0].http.path: must start with /"},
		{"http status", `"status": 200`, `"status": 20`, "checks[0].http.status: must be between"},
		{"http text", `"contains": "ok"`, `"contains": "\u0007"`, "checks[0].http.contains: must not contain"},
		{"empty command", `["nginx", "-t"]`, `[]`, "checks[2].exec.command: must not be empty"},
		{"blank argument", `"-t"`, `""`, "checks[2].exec.command[1]: must not be empty"},
		{"no hints", `["Read the service logs."]`, `[]`, "hints: must have at least one"},
		{"root cause as text", `{
    "options": { "bad-config": "Bad configuration", "port-in-use": "The port is in use" },
    "answer": "bad-config"
  }`, `"text"`, "/root_cause"},
		{"one option", `, "port-in-use": "The port is in use"`, ``, "root_cause.options: must have between"},
		{"option identifier", `"port-in-use"`, `"Port"`, `root_cause.options: "Port" must use lowercase`},
		{"empty option", `"The port is in use"`, `""`, "root_cause.options.port-in-use: must not be empty"},
		{"unknown answer", `"answer": "bad-config"`, `"answer": "dns"`, "root_cause.answer: must be one of the options"},
		{"unknown field", `"category"`, `"privileged": true, "category"`, "privileged"},
		{"field name case", `"title"`, `"Title"`, "Title"},
		{"duplicate field", `"category"`, `"title": "x", "category"`, "duplicate"},
		{"environment", `"category"`, `"environment": "docker", "category"`, "environment: must be kubernetes"},
		{"environment in version 1", `"category"`, `"environment": "kubernetes", "category"`, "environment: needs schema_version 2"},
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
	for _, field := range []string{"schema_version", "title", "category", "difficulty", "estimated_minutes", "checks", "hints", "root_cause.options", "root_cause.answer"} {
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
