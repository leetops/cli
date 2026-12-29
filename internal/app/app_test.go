package app

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/leetops/cli/internal/docker"
	"github.com/leetops/cli/internal/signature"
	"github.com/leetops/cli/internal/ui"
	"github.com/leetops/cli/internal/update"
	"github.com/leetops/cli/scenario"
)

// player runs commands like a person without a terminal.
type player struct {
	t      *testing.T
	home   string
	verify func(context.Context, string, string) error
	shell  func(id, tools string) error

	releases *update.Source
}

func refuse(context.Context, string, string) error { return signature.ErrNone }

func newPlayer(t *testing.T) *player {
	t.Helper()
	p := &player{t: t, home: t.TempDir(), verify: refuse, shell: func(string, string) error { return nil }}
	t.Setenv("LEETOPS_HOME", p.home)
	t.Setenv("LEETOPS_CATALOG", t.TempDir())
	t.Setenv("LEETOPS_LANG", "")
	return p
}

// run returns the exit status and what the command printed.
func (p *player) run(input string, args ...string) (int, string) {
	p.t.Helper()
	var out bytes.Buffer
	a := &App{
		ui:     &ui.UI{In: strings.NewReader(input), Out: &out, Width: 200},
		verify: p.verify,
		shell:  p.shell,

		releases: p.releases,
	}
	// Clean-up functions run when the context of the test is already cancelled.
	return a.run(context.WithoutCancel(p.t.Context()), args), out.String()
}

func (p *player) expect(status int, want, input string, args ...string) {
	p.t.Helper()
	got, out := p.run(input, args...)
	if got != status || !strings.Contains(out, want) {
		p.t.Fatalf("leetops %s: status %d, want %d with %q. Output:\n%s", strings.Join(args, " "), got, status, want, out)
	}
}

func needDocker(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("needs Docker")
	}
	if err := docker.Ping(t.Context()); err != nil {
		t.Skip(err)
	}
}

func TestCommandLine(t *testing.T) {
	p := newPlayer(t)
	p.expect(0, "Something just broke.", "")
	p.expect(0, "Something just broke.", "", "--help")
	p.expect(0, Version, "", "--version")
	p.expect(0, "Algo acaba de romperse.", "", "--lang", "es")
	p.expect(0, "Something just broke.", "", "--lang", "fr")
	p.expect(1, "There is no command play", "", "play")
	p.expect(1, "Usage: leetops start <id>", "", "start")
	p.expect(1, "Usage: leetops stop", "", "stop", "now")
	p.expect(1, "bogus", "", "--bogus")
	p.expect(1, "There is no open scenario", "", "check")
	p.expect(1, "There is no open scenario", "", "hint")
	p.expect(1, "Usage: leetops postmortem", "", "postmortem")
	p.expect(1, "must be an https address", "", "list", "--catalog", "http://example.com")
}

// A mission can be read before the scenario is opened, without Docker and
// without giving away the solution.
func TestPreview(t *testing.T) {
	p := newPlayer(t)
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	f := publish(t, dir)
	for _, id := range []string{"1", "0001"} {
		p.expect(0, "leetops start 0001", "", "brief", id, "--catalog", dir)
	}
	_, out := p.run("", "brief", "1", "--catalog", dir)
	for _, want := range []string{f.Manifest.Title, f.Manifest.Category, "min"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing:\n%s", want, out)
		}
	}
	if strings.Contains(out, f.Manifest.Hints[0]) || strings.Contains(out, f.Manifest.RootCause.Options[f.Manifest.RootCause.Answer]) {
		t.Errorf("the solution is visible:\n%s", out)
	}
	p.expect(1, "leetops list", "", "brief", "9999", "--catalog", dir)
	p.expect(1, "There is no open scenario", "", "brief")
}

func TestPostmortemOfAnotherScenario(t *testing.T) {
	p := newPlayer(t)
	dir := t.TempDir()
	publish(t, dir)
	p.expect(1, "Solve 0001 first", "", "postmortem", "1", "--catalog", dir)
	for _, id := range []string{"000", "9999", "nginx"} {
		p.expect(1, "There is no scenario "+id, "", "postmortem", id, "--catalog", dir)
	}

	// Nothing answers at this address.
	server := httptest.NewServer(nil)
	server.Close()
	p.expect(1, "Solve 0001 first", "", "postmortem", "1", "--catalog", server.URL)
}

func TestDamagedState(t *testing.T) {
	p := newPlayer(t)
	if err := os.WriteFile(filepath.Join(p.home, "session.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.expect(1, "leetops stop", "", "check")
}

func TestLocalProblems(t *testing.T) {
	p := newPlayer(t)
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	p.expect(1, "Docker is not installed", "", "start", "1")
	if runtime.GOOS == "windows" {
		return // the fake command is a shell script
	}
	script := "#!/bin/sh\necho 'Cannot connect to the Docker daemon at unix:///x. Is the docker daemon running?' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o700); err != nil { //nolint:gosec // a fake command
		t.Fatal(err)
	}
	p.expect(1, "Docker is not running", "", "start", "1")
}

func TestNewScenarioIsValid(t *testing.T) {
	p := newPlayer(t)
	dir := filepath.Join(t.TempDir(), "my-scenario")
	p.expect(0, "Created", "", "new", dir)
	p.expect(1, "already exists", "", "new", dir)
	p.expect(1, "folder name", "", "new", filepath.Join(t.TempDir(), "My Scenario"))
	if _, err := scenario.Load(dir); err != nil {
		t.Fatal(err)
	}
	needDocker(t)
	p.expect(0, "The scenario works", "", "test", dir)
}

const fix = "mv /srv/report.txt.old /srv/report.txt"

func inside(t *testing.T, name, script string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "docker", "exec", name, "sh", "-c", script).CombinedOutput(); err != nil { //nolint:gosec // test commands
		t.Fatalf("%v: %s", err, out)
	}
}

func TestPlayFolder(t *testing.T) {
	needDocker(t)
	p := newPlayer(t)
	dir := filepath.Join(t.TempDir(), "play-folder")
	p.expect(0, "", "", "new", dir)
	t.Cleanup(func() { _ = docker.Remove(context.Background(), "leetops-play-folder") })

	p.expect(0, "Environment started", "", "start", dir)
	p.expect(1, "still open. Add --yes", "", "start", dir)
	p.expect(0, "Environment started", "", "start", dir, "--yes")
	p.expect(1, "✗ The report can be read", "", "check")
	p.expect(1, "Solve Write a short title first", "", "postmortem")
	p.expect(0, "Hint 1 of 1", "", "hint")
	inside(t, "leetops-play-folder", fix)
	p.expect(1, "choose the root cause", "", "check")
	p.expect(1, "Not the root cause", "1\n", "check")
	p.expect(0, "1 hint", "2\n", "check")
	p.expect(0, "What happened.", "", "postmortem")
	p.expect(0, "Nothing was left behind", "", "stop")
	p.expect(0, "There is no open scenario", "", "stop")

	containers, err := docker.Containers(t.Context(), docker.Play)
	if err != nil || len(containers) != 0 {
		t.Errorf("containers left: %v, %v", containers, err)
	}
	if found, err := docker.HasImage(t.Context(), scenario.LocalImage("play-folder")); found || err != nil {
		t.Errorf("image left: %v, %v", found, err)
	}
}

// The commands also work from the shell of the scenario.
func TestInside(t *testing.T) {
	needDocker(t)
	p := newPlayer(t)
	dir := filepath.Join(t.TempDir(), "from-inside")
	p.expect(0, "", "", "new", dir)
	t.Cleanup(func() { p.run("", "stop") })
	p.expect(0, "", "", "start", dir)

	ask := func(id, tools, input, command string) (int, string) {
		cmd := exec.CommandContext(t.Context(), "docker", "exec", "--interactive", id, "sh", "-c", tools+"/leetops "+command) //nolint:gosec // test commands
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		if _, ok := errors.AsType[*exec.ExitError](err); err != nil && !ok {
			t.Error(err)
		}
		return cmd.ProcessState.ExitCode(), string(out)
	}
	folder := ""
	p.shell = func(id, tools string) error {
		folder = tools
		for _, tc := range []struct {
			command, input string
			status         int
			want           string
		}{
			{"brief", "", 0, "Write a short title"},
			{"check", "", 1, "✗ The report can be read"},
			{"hint", "", 0, "Hint 1 of 1"},
			{"postmortem", "", 1, "Solve Write a short title first"},
			{"stop", "", 1, "Inside a scenario you can use"},
			{"", "", 1, "Inside a scenario you can use"},
			{"'check; touch /tmp/no'", "", 1, "Inside a scenario you can use"},
		} {
			if status, out := ask(id, tools, tc.input, tc.command); status != tc.status || !strings.Contains(out, tc.want) {
				t.Errorf("%s: status %d, %q", tc.command, status, out)
			}
		}
		inside(t, id, "! ls /tmp/no 2>/dev/null; "+fix)
		if status, out := ask(id, tools, "", "check"); status != 1 {
			t.Errorf("no answer: status %d, %q", status, out)
		}
		if status, out := ask(id, tools, "1\n", "check"); status != 1 || !strings.Contains(out, "Not the root cause") {
			t.Errorf("wrong answer: status %d, %q", status, out)
		}
		if status, out := ask(id, tools, "2\n", "check"); status != 0 || !strings.Contains(out, "Solved") || !strings.Contains(out, "exit, leetops stop") {
			t.Errorf("right answer: status %d, %q", status, out)
		}
		return nil
	}
	p.expect(0, "leetops brief", "", "shell")
	if folder == "" {
		t.Fatal("the commands were not available")
	}
	inside(t, "leetops-from-inside", "! ls "+folder+" 2>/dev/null; ! pgrep -f "+folder+"/requests 2>/dev/null")
	p.expect(0, "$? 0", "", "brief")
}

func TestStoppedContainer(t *testing.T) {
	needDocker(t)
	p := newPlayer(t)
	dir := filepath.Join(t.TempDir(), "stopped-container")
	p.expect(0, "", "", "new", dir)
	t.Cleanup(func() { p.run("", "stop") })
	p.expect(0, "", "", "start", dir)
	if err := exec.CommandContext(t.Context(), "docker", "kill", "leetops-stopped-container").Run(); err != nil {
		t.Fatal(err)
	}
	p.expect(1, "not running any more", "", "check")
	p.expect(1, "not running any more", "", "shell")
	p.expect(0, "Environment started", "", "start", dir)
	p.expect(0, "Nothing was left behind", "", "stop")
}

// A scenario that breaks its contract must not pass the test command.
func TestBadContracts(t *testing.T) {
	needDocker(t)
	p := newPlayer(t)
	for name, tc := range map[string]struct{ file, data, want string }{
		"not-broken":     {"break.sh", "#!/bin/sh\n", "nothing to solve"},
		"not-solved":     {"solution.sh", "#!/bin/sh\n", "still fail after solution.sh"},
		"solution-fails": {"solution.sh", "#!/bin/sh\nexit 3\n", "ended with status 3"},
		"stops-early":    {"Dockerfile", "FROM debian:stable-slim\nCOPY break.sh /b\nCMD [\"true\"]\n", "stopped by itself"},
		"build-fails":    {"break.sh", "#!/bin/sh\nexit 7\n", "Docker reported an error"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), name)
			p.expect(0, "", "", "new", dir)
			if err := os.WriteFile(filepath.Join(dir, tc.file), []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			p.expect(1, tc.want, "", "test", dir)
			if left, err := docker.Containers(t.Context(), docker.Test); err != nil || len(left) != 0 {
				t.Errorf("containers left: %v, %v", left, err)
			}
		})
	}
}

// What a hostile container tries must fail.
func TestContainerIsRestricted(t *testing.T) {
	needDocker(t)
	p := newPlayer(t)
	dir := filepath.Join(t.TempDir(), "restricted")
	p.expect(0, "", "", "new", dir)
	t.Cleanup(func() { p.run("", "stop") })
	p.expect(0, "", "", "start", dir)
	const name = "leetops-restricted"
	for _, script := range []string{
		"! mount -t tmpfs none /mnt 2>/dev/null",             // no SYS_ADMIN
		"! ls /var/run/docker.sock 2>/dev/null",              // no Docker socket
		"! chroot / true 2>/dev/null",                        // no SYS_CHROOT
		"! mknod /tmp/x b 8 0 2>/dev/null",                   // no MKNOD
		"grep -q 'NoNewPrivs:.1' /proc/self/status",          // setuid programs gain nothing
		"! (echo x > /proc/sys/kernel/hostname) 2>/dev/null", // read-only kernel settings
	} {
		inside(t, name, script)
	}
	out, err := exec.CommandContext(t.Context(), "docker", "inspect", "--format",
		"{{.HostConfig.Privileged}} {{.HostConfig.Memory}} {{.HostConfig.NanoCpus}} {{.HostConfig.PidsLimit}} {{len .Mounts}}", name).Output()
	if err != nil || strings.TrimSpace(string(out)) != "false 536870912 1000000000 256 0" {
		t.Errorf("unexpected limits: %s, %v", out, err)
	}
}

// What a hostile author writes must be refused by the cluster itself.
func TestClusterRefuses(t *testing.T) {
	needDocker(t)
	for _, image := range []string{scenario.ClusterImage, "ghcr.io/leetops/base-kubernetes:1"} {
		if found, err := docker.HasImage(t.Context(), image); !found || err != nil {
			t.Skipf("needs the image %s: %v", image, err)
		}
	}
	p := newPlayer(t)
	pod := func(spec string) string {
		return "{apiVersion: v1, kind: Pod, metadata: {name: x}, spec: {" + spec + "}}"
	}
	binding := "roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: cluster-admin}, subjects: [{kind: ServiceAccount, name: default, namespace: default}]}"
	for name, object := range map[string]string{
		"privileged":      pod("containers: [{name: a, image: busybox, securityContext: {privileged: true}}]"),
		"host-path":       pod("containers: [{name: a, image: busybox}], volumes: [{name: h, hostPath: {path: /}}]"),
		"host-network":    pod("hostNetwork: true, containers: [{name: a, image: busybox}]"),
		"host-pid":        pod("hostPID: true, containers: [{name: a, image: busybox}]"),
		"namespace":       "{apiVersion: v1, kind: Namespace, metadata: {name: x, labels: {pod-security.kubernetes.io/enforce: privileged}}}",
		"cluster-binding": "{apiVersion: rbac.authorization.k8s.io/v1, kind: ClusterRoleBinding, metadata: {name: x}, " + binding,
		"admin-binding":   "{apiVersion: rbac.authorization.k8s.io/v1, kind: RoleBinding, metadata: {name: x}, " + binding,
		"system":          "{apiVersion: v1, kind: ConfigMap, metadata: {name: x, namespace: kube-system}}",
		"volume":          "{apiVersion: v1, kind: PersistentVolume, metadata: {name: x}, spec: {capacity: {storage: 1Gi}, accessModes: [ReadWriteOnce], hostPath: {path: /}}}",
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "hostile-"+name)
			p.expect(0, "", "", "new", dir)
			if err := os.Mkdir(filepath.Join(dir, "manifests"), 0o750); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(dir, scenario.ManifestFile))
			if err != nil {
				t.Fatal(err)
			}
			for file, text := range map[string]string{
				scenario.ManifestFile: strings.Replace(string(data), "schema_version: 1", "schema_version: 2\nenvironment: kubernetes", 1),
				scenario.DockerFile:   "FROM ghcr.io/leetops/base-kubernetes:1\nCOPY break.sh /\nCOPY manifests /manifests\n",
				"manifests/x.yaml":    object,
			} {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			p.expect(1, "orbidden", "", "start", dir)
			if left, err := docker.Containers(t.Context(), docker.Play); err != nil || len(left) != 0 {
				t.Errorf("containers left: %v, %v", left, err)
			}
		})
	}
}

// An image that is not signed must not be downloaded, even if it is known.
func TestUnsignedImage(t *testing.T) {
	needDocker(t)
	p := newPlayer(t)
	dir := t.TempDir()
	publish(t, dir)
	p.expect(1, "will not run: the image is not signed", "", "start", "1", "--catalog", dir)
}

// publish writes a catalog with one scenario whose image is not signed.
func publish(t *testing.T, dir string) *scenario.Folder {
	t.Helper()
	f, err := scenario.Load("../../scenario/testdata/uploads-fail-after-deploy")
	if err != nil {
		t.Fatal(err)
	}
	data, err := scenario.Encode(scenario.Publish(f, "0001", "ghcr.io/leetops/x@sha256:"+strings.Repeat("0", 64)))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "scenarios"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenarios", "0001.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}
