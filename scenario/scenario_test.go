package scenario

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const example = "testdata/uploads-fail-after-deploy"

// copyExample returns a copy of the valid example that a test can change.
func copyExample(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), filepath.Base(example))
	if err := os.CopyFS(dir, os.DirFS(example)); err != nil {
		t.Fatal(err)
	}
	return dir
}

func write(t *testing.T, dir, name, data string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func replace(t *testing.T, dir, name, old, text string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // test files
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("%s does not contain %q", name, old)
	}
	write(t, dir, name, strings.Replace(string(data), old, text, 1))
}

func TestLoad(t *testing.T) {
	f, err := Load(example)
	if err != nil {
		t.Fatal(err)
	}
	if f.Slug != "uploads-fail-after-deploy" || !strings.HasPrefix(f.Brief, "It is 18:40") || len(f.Solution) == 0 {
		t.Errorf("unexpected folder: %+v", f)
	}
	// The player must not find the solution inside the image.
	if got, want := slices.Sorted(maps.Keys(f.Build)), []string{"Dockerfile", "app.py", "break.sh"}; !slices.Equal(got, want) {
		t.Errorf("build files: got %v, want %v", got, want)
	}
}

func TestLoadHostile(t *testing.T) {
	const from = "FROM python:3.13-slim\n"
	dockerfile := func(old, text string) func(*testing.T, string) {
		return func(t *testing.T, dir string) { replace(t, dir, DockerFile, old, text) }
	}
	file := func(name, data string) func(*testing.T, string) {
		return func(t *testing.T, dir string) { write(t, dir, name, data) }
	}
	cases := []struct {
		name   string
		change func(t *testing.T, dir string)
		want   string
	}{
		{"missing solution", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, SolutionFile)); err != nil {
				t.Fatal(err)
			}
		}, "solution.sh: missing file"},
		{"link", func(t *testing.T, dir string) {
			if err := os.Symlink("/etc/passwd", filepath.Join(dir, "users")); err != nil {
				t.Skip(err)
			}
		}, "not links"},
		{"folder link", func(t *testing.T, dir string) {
			if err := os.Symlink("/etc", filepath.Join(dir, "etc")); err != nil {
				t.Skip(err)
			}
		}, "not links"},
		{"unknown file", file("notes.txt", "x"), "notes.txt: unknown file"},
		{"hidden file", file(".env", "x"), "file names use only"},
		{"file name with a line break", func(t *testing.T, dir string) {
			if runtime.GOOS == "windows" {
				t.Skip("Windows does not allow the name")
			}
			write(t, dir, "a\nb", "x")
		}, "file names use only"},
		{"option as a file name", file("-x", "x"), "file names use only"},
		{"windows line breaks", file("app.py", "a\r\nb"), "use Unix line breaks"},
		{"binary", file("app.py", "\x7fELF\x00"), "only UTF-8 text"},
		{"escape sequence in the brief", file(BriefFile, "\x1b]0;x\x07"), "only UTF-8 text"},
		{"reordered text in a script", file("app.py", "# \u202e"), "only UTF-8 text"},
		{"empty brief", file(BriefFile, " \n"), "brief.md: must not be empty"},
		{"long postmortem", file(PostmortemFile, strings.Repeat("a", maxDocumentSize+1)), "postmortem.md: must not be larger"},
		{"large folder", file("app.py", strings.Repeat("a", MaxFolderSize)), "larger than 1 MB"},
		{"many files", func(t *testing.T, dir string) {
			for i := range MaxFiles {
				write(t, dir, "data/f"+strings.Repeat("x", i), "x")
			}
		}, "more than 50 files"},
		{"invalid manifest", file(ManifestFile, "schema_version: 1"), "scenario.yaml: invalid manifest"},
		{"both problems at once", func(t *testing.T, dir string) {
			write(t, dir, ManifestFile, "x: 1")
			write(t, dir, "notes.txt", "x")
		}, "notes.txt"},

		{"empty Dockerfile", file(DockerFile, ""), "must start with FROM"},
		{"other base image", dockerfile("python:3.13-slim", "evil/python:3.13"), "base image is not allowed"},
		{"base image without a tag", dockerfile("python:3.13-slim", "python"), "base image is not allowed"},
		{"base image from another registry", dockerfile("python:3.13-slim", "evil.example/debian:12"), "base image is not allowed"},
		{"other platform", dockerfile("FROM python", "FROM --platform=linux/386 python"), "base image is not allowed"},
		{"second stage", dockerfile(from, "FROM evil:1 AS x\n"+from), "base image is not allowed"},
		{"custom frontend", dockerfile(from, "# syntax=evil/frontend\n"+from), "parser directives"},
		{"custom frontend after a shebang", dockerfile(from, "#!x\n#syntax = evil/frontend\n"+from), "parser directives"},
		{"custom frontend with slashes", dockerfile(from, "//syntax=evil/frontend\n"+from), "not allowed"},
		{"escape directive", dockerfile(from, "# escape=`\n"+from), "parser directives"},
		{"download", dockerfile("EXPOSE", "ADD https://evil.example/x /x\nEXPOSE"), "ADD is not allowed"},
		{"build mount", dockerfile("RUN sh", "RUN --mount=type=bind,target=/x sh"), "RUN options"},
		{"build network", dockerfile("RUN sh", "RUN \\\n  --network=host sh"), "RUN options"},
		{"insecure build", dockerfile("RUN sh", "run --security=insecure sh"), "RUN options"},
		{"copy from an image", dockerfile("COPY app.py", "COPY --from=evil/image app.py"), "COPY option"},
		{"copy the solution", dockerfile("COPY app.py", "COPY solution.sh"), "solution.sh does not exist or is not available"},
		{"copy from outside", dockerfile("COPY app.py", "COPY ../../etc/passwd"), "does not exist"},
		{"heredoc", dockerfile("EXPOSE", "RUN <<EOF\nid\nEOF\nEXPOSE"), "heredocs"},
		{"volume", dockerfile("EXPOSE", "VOLUME /x\nEXPOSE"), "VOLUME is not allowed"},
		{"trigger", dockerfile("EXPOSE", "ONBUILD RUN id\nEXPOSE"), "ONBUILD is not allowed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := copyExample(t)
			tc.change(t, dir)
			_, err := Load(dir)
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not contain %q", err, tc.want)
			}
		})
	}
}

func TestLoadAcceptsCommonDockerfiles(t *testing.T) {
	dir := copyExample(t)
	write(t, dir, "conf/site.conf", "x")
	write(t, dir, "conf/extra/a.conf", "x")
	write(t, dir, "one.txt", "x")
	replace(t, dir, DockerFile, "EXPOSE 8080", `# syntax is only special at the top
COPY --chown=app:app --chmod=600 conf/ /etc/conf/
COPY *.txt /srv/
RUN true \
    # a comment in the middle
    && true
EXPOSE 8080`)
	if _, err := Load(dir); err != nil {
		t.Error(err)
	}
}

func TestCheckSlug(t *testing.T) {
	for _, slug := range []string{"abc", "nginx-wont-start", "a1-2", strings.Repeat("a", 60)} {
		if err := CheckSlug(slug); err != nil {
			t.Error(err)
		}
	}
	for _, slug := range []string{"", "ab", "Nginx", "a--b", "-abc", "abc-", "a_b", "a b", "../abc", "abc\n", strings.Repeat("a", 61)} {
		if CheckSlug(slug) == nil {
			t.Errorf("%q must be rejected", slug)
		}
	}
}

func published(t *testing.T) *Published {
	t.Helper()
	f, err := Load(example)
	if err != nil {
		t.Fatal(err)
	}
	return Publish(f, "0001", "ghcr.io/leetops/"+f.Slug+"@sha256:"+strings.Repeat("a", 64))
}

func TestPublishedRoundTrip(t *testing.T) {
	data, err := Encode(published(t))
	if err != nil {
		t.Fatal(err)
	}
	p, err := ParsePublished(data)
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "0001" || p.Title != "Uploads fail after a deploy" || len(p.RootCause.Options) != 3 {
		t.Errorf("unexpected scenario: %+v", p)
	}
	for range 5 {
		if again, err := Encode(p); err != nil || string(again) != string(data) {
			t.Fatalf("the output changes between runs: %v", err)
		}
	}
	index, err := Encode(Index{Scenarios: []Entry{p.Entry()}})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ParseIndex(index); err != nil || got.Scenarios[0].Slug != p.Slug {
		t.Errorf("unexpected index: %+v, %v", got, err)
	}
}

func TestParsePublishedHostile(t *testing.T) {
	data, err := Encode(published(t))
	if err != nil {
		t.Fatal(err)
	}
	valid := string(data)
	digest := "@sha256:" + strings.Repeat("a", 64)
	cases := []struct{ name, old, new, want string }{
		{"other registry", "ghcr.io/leetops/", "evil.example/leetops/", "image:"},
		{"other owner", "ghcr.io/leetops/", "ghcr.io/evil/", "image:"},
		{"tag instead of digest", digest, ":latest", "image:"},
		{"docker option", `"ghcr.io/leetops/uploads-fail-after-deploy` + digest, `"--privileged`, "image:"},
		{"short id", `"0001"`, `"1"`, "id:"},
		{"path in the slug", `"slug": "uploads-fail-after-deploy"`, `"slug": "../x"`, "folder name"},
		{"escape sequence in the brief", "It is 18:40", `\u001b[2J`, "brief: must not contain control"},
		{"escape sequence in the title", "Uploads fail after a deploy", `\u001b[2J`, "title:"},
		{"unknown field", `"slug"`, `"privileged": true, "slug"`, "privileged"},
		{"language", `"en"`, `"../en"`, "languages:"},
		{"language of a translation", `"languages"`, `"translations": {"../x": {}}, "languages"`, "is not a language code"},
		{"newer schema with new fields", `"schema_version": 1`, `"schema_version": 3, "containers": []`, "newer schema_version"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(valid, tc.old) {
				t.Fatalf("%q is not in the document", tc.old)
			}
			_, err := ParsePublished([]byte(strings.Replace(valid, tc.old, tc.new, 1)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got error %v, want %q", err, tc.want)
			}
		})
	}
}

func TestKubernetes(t *testing.T) {
	dir := copyExample(t)
	replace(t, dir, ManifestFile, "schema_version: 1", "schema_version: 2\nenvironment: kubernetes")
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "manifests: must have at least one") {
		t.Fatalf("got error %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "manifests"), 0o750); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "manifests/app.yaml", "kind: Pod\n")
	replace(t, dir, DockerFile, "COPY app.py", "COPY manifests /manifests\nCOPY app.py")
	f, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	// Only the cluster of LeetOps can run with privileges.
	digest := "@sha256:" + strings.Repeat("a", 64)
	image := "ghcr.io/leetops/scenarios" + digest
	for cluster, good := range map[string]bool{
		"ghcr.io/leetops/base-kubernetes" + digest: true,
		"":                                      false,
		ClusterImage:                            false,
		image:                                   false,
		"ghcr.io/evil/base-kubernetes" + digest: false,
		"rancher/k3s" + digest:                  false,
	} {
		p := Publish(f, "0001", image)
		p.ClusterImage = cluster
		if err := p.Validate(); (err == nil) != good {
			t.Errorf("%q: got error %v", cluster, err)
		}
	}
	if err := Publish(f, "0001", LocalImage(f.Slug)).Validate(); err != nil {
		t.Errorf("a local scenario must use the local cluster: %v", err)
	}
	p := published(t)
	p.ClusterImage = "ghcr.io/leetops/base-kubernetes" + digest
	if p.Validate() == nil {
		t.Error("a scenario without Kubernetes must not have a cluster")
	}
}

func TestParseIndexInvalid(t *testing.T) {
	entry := `{"id":"0001","slug":"abc","title":"T","category":"linux","difficulty":"easy","estimated_minutes":1,"languages":["en"]}`
	for _, data := range []string{
		`{`,
		`{"scenarios":[` + entry + `,` + entry + `]}`,
		`{"scenarios":[` + strings.Replace(entry, "0001", "../1", 1) + `]}`,
		`{"scenarios":[` + strings.Replace(entry, `"T"`, `"\u001b[2J"`, 1) + `]}`,
		`{"scenarios":[` + strings.Replace(entry, "easy", "x", 1) + `]}`,
	} {
		if _, err := ParseIndex([]byte(data)); err == nil {
			t.Errorf("%s must be rejected", data)
		}
	}
}

const spanish = `title: Las subidas fallan tras un despliegue
checks:
  - Se aceptan subidas
  - La carpeta de subidas no está abierta a todos
hints:
  - La aplicación está en marcha. Pregúntale qué falla en /health.
  - Compara el usuario de la aplicación con el dueño de /srv/uploads.
root_cause:
  disk-full: El disco está lleno
  wrong-owner: La carpeta es de otro usuario
  app-crashed: La aplicación se cayó
`

func translate(t *testing.T, dir string) {
	t.Helper()
	write(t, dir, "scenario.es.yaml", spanish)
	write(t, dir, "brief.es.md", "Son las 18:40 de un viernes.")
	write(t, dir, "postmortem.es.md", "**Qué pasó.** El despliegue.")
}

func TestTranslation(t *testing.T) {
	dir := copyExample(t)
	translate(t, dir)
	f, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Build) != 3 {
		t.Errorf("the translation must not reach the build: %d files", len(f.Build))
	}
	data, err := Encode(Publish(f, "0001", LocalImage(f.Slug)))
	if err != nil {
		t.Fatal(err)
	}
	p, err := ParsePublished(data)
	if err != nil {
		t.Fatal(err)
	}
	es, fr := p.In("es"), p.In("fr")
	if !slices.Equal(p.Languages, []string{"en", "es"}) || fr != p || p.Title != "Uploads fail after a deploy" {
		t.Errorf("unexpected English scenario: %+v", p)
	}
	if es.Title != "Las subidas fallan tras un despliegue" || es.Checks[0].Name != "Se aceptan subidas" ||
		es.Checks[0].HTTP == nil || es.RootCause.Options["disk-full"] != "El disco está lleno" ||
		es.RootCause.Answer != "wrong-owner" || es.Brief != "Son las 18:40 de un viernes." {
		t.Errorf("unexpected Spanish scenario: %+v", es)
	}
	if p.Checks[0].Name != "Uploads are accepted" {
		t.Error("the original texts changed")
	}
	if e := p.Entry(); e.TitleIn("es") != es.Title || e.TitleIn("fr") != p.Title {
		t.Errorf("unexpected entry: %+v", e)
	}
}

func TestTranslationInvalid(t *testing.T) {
	for name, tc := range map[string]struct{ file, old, new, want string }{
		"other number of checks": {"scenario.es.yaml", "  - Se aceptan subidas\n", "", "checks: must have 2 texts"},
		"other options":          {"scenario.es.yaml", "disk-full", "disk", "root_cause: must have the same options"},
		"fields of the manifest": {"scenario.es.yaml", "title:", "category: x\ntitle:", "category"},
		"escape sequence":        {"scenario.es.yaml", "Se aceptan subidas", `"\e[2J"`, "control characters"},
		"empty document":         {"brief.es.md", "Son las 18:40 de un viernes.", "", "brief.es.md: must not be empty"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := copyExample(t)
			translate(t, dir)
			replace(t, dir, tc.file, tc.old, tc.new)
			if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got error %v, want %q", err, tc.want)
			}
		})
	}
	dir := copyExample(t)
	write(t, dir, "brief.es.md", "Solo el resumen.")
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "translation is not complete") {
		t.Errorf("got error %v", err)
	}
}
