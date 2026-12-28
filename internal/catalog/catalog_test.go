package catalog

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leetops/cli/scenario"
)

func document(t *testing.T, image string) []byte {
	t.Helper()
	f, err := scenario.Load("../../scenario/testdata/uploads-fail-after-deploy")
	if err != nil {
		t.Fatal(err)
	}
	data, err := scenario.Encode(scenario.Publish(f, "0001", image))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestOpenAddresses(t *testing.T) {
	for _, address := range []string{t.TempDir(), "https://example.com/x/", "http://localhost:4000", "http://127.0.0.1:1", "http://[::1]:1"} {
		if _, err := Open(address, t.TempDir()); err != nil {
			t.Errorf("%s: %v", address, err)
		}
	}
	for _, address := range []string{"", "missing-folder", "http://example.com", "ftp://example.com", "https://", "file:///etc", "http://localhost.example.com"} {
		if _, err := Open(address, t.TempDir()); !errors.Is(err, ErrAddress) {
			t.Errorf("%s: got %v", address, err)
		}
	}
}

func TestSavedCopy(t *testing.T) {
	data := document(t, scenario.LocalImage("uploads-fail-after-deploy"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/base/scenarios/0001.json" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	defer server.Close()
	c, err := Open(server.URL+"/base", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Scenario(t.Context(), "0002"); !errors.Is(err, ErrNotFound) {
		t.Errorf("got %v", err)
	}
	if _, err := c.Scenario(t.Context(), "../index"); !errors.Is(err, ErrNotFound) {
		t.Errorf("got %v", err)
	}
	if _, err := c.Scenario(t.Context(), "0001"); err != nil || c.Offline {
		t.Fatalf("offline %v, %v", c.Offline, err)
	}
	if _, err := c.Index(t.Context()); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a server without a catalog: got %v", err)
	}
	server.Close()
	if p, err := c.Scenario(t.Context(), "0001"); err != nil || !c.Offline || p.ID != "0001" {
		t.Errorf("offline %v, %v", c.Offline, err)
	}
	if _, err := c.Index(t.Context()); !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrUnavailable) {
		t.Errorf("got %v", err)
	}
}

func TestLocalImagesNeedALocalCatalog(t *testing.T) {
	data := document(t, scenario.LocalImage("uploads-fail-after-deploy"))
	c, err := Open("https://catalog.invalid", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The saved copy is validated like any other answer.
	saved := filepath.Join(c.cache, "scenarios", "0001.json")
	if err := os.MkdirAll(filepath.Dir(saved), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(saved, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Scenario(t.Context(), "0001"); !errors.Is(err, ErrLocalImage) {
		t.Errorf("got %v", err)
	}
}

func TestInvalidFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "scenarios"), 0o750); err != nil {
		t.Fatal(err)
	}
	data := document(t, "ghcr.io/leetops/x@sha256:"+strings.Repeat("0", 64))
	for name, text := range map[string]string{
		"0002": string(data), // the number is another one
		"0003": "<html>",
		"0004": strings.Replace(strings.Replace(string(data), "0001", "0004", 1), "ghcr.io/leetops", "evil.example", 1),
	} {
		if err := os.WriteFile(filepath.Join(dir, "scenarios", name+".json"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := Open(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Scenario(t.Context(), name); err == nil {
			t.Errorf("%s must be rejected", name)
		} else if _, ok := errors.AsType[*InvalidError](err); !ok {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
