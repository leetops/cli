package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/leetops/cli/internal/signature"
)

// The test program also acts as a version of the CLI, so that the tests can
// replace a real program on every system.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "--version":
			fmt.Println("leetops 1.2.0")
			return
		case "--wait":
			fmt.Println("ready")
			_, _ = io.Copy(io.Discard, os.Stdin)
			return
		}
	}
	os.Exit(m.Run())
}

func pack(t *testing.T, name, content string) string {
	t.Helper()
	var out bytes.Buffer
	if runtime.GOOS == "windows" {
		w := zip.NewWriter(&out)
		file, err := w.Create(name + ".exe")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte(content))
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	zipped := gzip.NewWriter(&out)
	w := tar.NewWriter(zipped)
	if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(content))
	if err := errors.Join(w.Close(), zipped.Close()); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func source(t *testing.T, files map[string]string) *Source {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer, ok := files[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(strings.ReplaceAll(answer, "HOST", "http://"+r.Host)))
	}))
	t.Cleanup(server.Close)
	return &Source{Address: server.URL + "/releases", Client: server.Client(), Verify: func(context.Context, [][]byte, string, signature.Signer) error { return nil }}
}

func release(tag, extra string) string {
	version := strings.TrimPrefix(tag, "v")
	return `{"tag_name":"` + tag + `"` + extra + `,"assets":[
		{"name":"` + archiveName(version) + `","browser_download_url":"HOST/archive"},
		{"name":"` + provenance + `","browser_download_url":"HOST/provenance"}]}`
}

func TestLatest(t *testing.T) {
	for name, tc := range map[string]struct{ list, want string }{
		"highest, not first": {release("v0.1.0-beta.2", "") + "," + release("v0.1.0-beta.10", "") + "," + release("v0.1.0-beta.9", ""), "0.1.0-beta.10"},
		"final after beta":   {release("v0.1.0", "") + "," + release("v0.1.0-beta.3", ""), "0.1.0"},
		"draft":              {release("v0.2.0", `,"draft":true`) + "," + release("v0.1.0", ""), "0.1.0"},
		"without files":      {`{"tag_name":"v0.2.0","assets":[]},` + release("v0.1.0", ""), "0.1.0"},
		"bad names":          {release("latest", "") + "," + release("vnext", ""), ""},
		"none":               {"", ""},
	} {
		got, err := source(t, map[string]string{"/releases": "[" + tc.list + "]"}).Latest(t.Context())
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		version := ""
		if got != nil {
			version = got.Version
		}
		if version != tc.want {
			t.Errorf("%s: got %q, want %q", name, version, tc.want)
		}
	}
	if _, err := source(t, map[string]string{"/releases": "<html>"}).Latest(t.Context()); err == nil {
		t.Error("a bad answer was accepted")
	}
	if _, err := source(t, nil).Latest(t.Context()); err == nil {
		t.Error("a 404 was accepted")
	}
}

func TestNewer(t *testing.T) {
	for _, tc := range []struct {
		version, than string
		want          bool
	}{
		{"0.1.0-beta.2", "0.1.0-beta.1", true},
		{"0.1.0-beta.1", "0.1.0-beta.1", false},
		{"0.1.0-beta.1", "0.1.0", false},
		{"0.1.0-beta.1", "0.0.0-20261228223310-f92bb83a2697", true},
		{"0.1.0-beta.1", "0.1.0-dev", false},
		{"", "0.1.0", false},
	} {
		if got := Newer(tc.version, tc.than); got != tc.want {
			t.Errorf("%s after %s: got %v", tc.version, tc.than, got)
		}
	}
}

func TestDownload(t *testing.T) {
	r := func(s *Source) *Release {
		base := strings.TrimSuffix(s.Address, "/releases")
		return &Release{Version: "1.2.0", archive: base + "/archive", provenance: base + "/provenance"}
	}
	s := source(t, map[string]string{"/archive": pack(t, "leetops", "program"), "/provenance": "{\"a\":1}\n{\"b\":2}\n"})
	s.Verify = func(_ context.Context, bundles [][]byte, digest string, signer signature.Signer) error {
		if len(bundles) != 2 || !strings.HasPrefix(digest, "sha256:") || signer.Workflow != workflow+"v1.2.0" {
			t.Errorf("got %s, %s, %v", bundles, digest, signer)
		}
		return nil
	}
	if got, err := s.Download(t.Context(), r(s)); err != nil || string(got) != "program" {
		t.Errorf("got %q, %v", got, err)
	}
	s.Verify = func(context.Context, [][]byte, string, signature.Signer) error { return signature.ErrNone }
	if _, err := s.Download(t.Context(), r(s)); !errors.Is(err, signature.ErrNone) {
		t.Errorf("a file without a good signature: got %v", err)
	}
	s = source(t, map[string]string{"/archive": pack(t, "other", "program"), "/provenance": "{}"})
	if _, err := s.Download(t.Context(), r(s)); err == nil {
		t.Error("an archive without the program was accepted")
	}
}

func TestInstall(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "leetops.exe")
	if err := os.WriteFile(path, program, 0o755); err != nil { //nolint:gosec // a program
		t.Fatal(err)
	}
	// The program is running while it is replaced, like in leetops update.
	running := exec.CommandContext(t.Context(), path, "--wait")
	in, _ := running.StdinPipe()
	out, _ := running.StdoutPipe()
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := out.Read(make([]byte, 5)); err != nil {
		t.Fatal(err)
	}

	marked := append(bytes.Clone(program), "new"...)
	for name, tc := range map[string]struct {
		program []byte
		version string
	}{"other version": {marked, "1.3.0"}, "not a program": {[]byte("x"), "1.2.0"}} {
		if err := Install(t.Context(), path, tc.program, tc.version); err == nil {
			t.Errorf("%s: it was installed", name)
		}
		if now, _ := os.ReadFile(path); !bytes.Equal(now, program) {
			t.Fatalf("%s: the program changed", name)
		}
	}
	if err := Install(t.Context(), path, marked, "1.2.0"); err != nil {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, marked) {
		t.Error("the program did not change")
	}
	_ = in.Close()
	if err := running.Wait(); err != nil {
		t.Error(err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".leetops-*")); len(left) > 0 {
		t.Errorf("files were left: %v", left)
	}

	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return // folders have no such limit there
	}
	if err := os.Chmod(filepath.Dir(path), 0o500); err != nil { //nolint:gosec // a folder
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(filepath.Dir(path), 0o700) }() //nolint:gosec // a folder
	if err := Install(t.Context(), path, marked, "1.2.0"); !errors.Is(err, ErrPermission) {
		t.Errorf("got %v", err)
	}
}
