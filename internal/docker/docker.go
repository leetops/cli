// Package docker runs containers through the docker command, so that it uses
// the same settings as the player.
package docker

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Problems of the player's computer that have their own message.
var (
	ErrMissing    = errors.New("docker is not installed")
	ErrStopped    = errors.New("docker is not running")
	ErrPermission = errors.New("no permission to use docker")
	ErrSpace      = errors.New("no space left")
	ErrNetwork    = errors.New("no internet connection")
	ErrPort       = errors.New("port in use")
)

// Error is any other failure of the docker command.
type Error struct{ Detail string }

func (e *Error) Error() string { return "docker: " + e.Detail }

// Label marks everything that LeetOps creates. Its value is a Role.
const Label = "io.github.leetops.role"

// Role says what a container is for.
type Role string

// Roles of the containers.
const (
	Play Role = "play"
	Test Role = "test"
)

// restrictions apply to every container. A scenario cannot change them.
var restrictions = []string{
	"--init",
	"--pull=never",
	"--restart=no",
	"--no-healthcheck",
	"--cap-drop=ALL",
	"--cap-add=CHOWN",
	"--cap-add=DAC_OVERRIDE",
	"--cap-add=FOWNER",
	"--cap-add=SETUID",
	"--cap-add=SETGID",
	"--cap-add=KILL",
	"--cap-add=NET_BIND_SERVICE",
	"--security-opt=no-new-privileges",
	"--memory=512m",
	"--memory-swap=512m",
	"--cpus=1",
	"--pids-limit=256",
	"--shm-size=64m",
	"--log-driver=json-file",
	"--log-opt=max-size=10m",
}

// command runs docker and returns its output without the final line break.
func command(ctx context.Context, stdin io.Reader, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // arguments are never read by a shell
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, &stdout, &stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", explain(err, stderr.String())
	}
	return strings.TrimSpace(stdout.String()), nil
}

// explain turns the failure of a docker command into one of the known problems.
func explain(err error, stderr string) error {
	if errors.Is(err, exec.ErrNotFound) {
		return ErrMissing
	}
	text := strings.ToLower(stderr)
	for _, known := range []struct {
		err   error
		texts []string
	}{
		{ErrPermission, []string{"permission denied while trying to connect"}},
		{ErrStopped, []string{"cannot connect to the docker daemon", "is the docker daemon running", "failed to connect to the docker api", "error during connect"}},
		{ErrSpace, []string{"no space left on device"}},
		{ErrPort, []string{"port is already allocated", "address already in use"}},
		{ErrNetwork, []string{"no such host", "tls handshake timeout", "i/o timeout", "network is unreachable", "temporary failure in name resolution", "connection refused"}},
	} {
		for _, s := range known.texts {
			if strings.Contains(text, s) {
				return known.err
			}
		}
	}
	detail := strings.TrimSpace(stderr)
	if detail == "" {
		detail = err.Error()
	}
	if lines := strings.Split(detail, "\n"); len(lines) > 25 {
		detail = strings.Join(lines[len(lines)-25:], "\n")
	}
	return &Error{detail}
}

// Ping reports whether Docker can be used.
func Ping(ctx context.Context) error {
	_, err := command(ctx, nil, "version", "--format", "{{.Server.Version}}")
	return err
}

// Build builds an image from files in memory, so that nothing else from the
// folder is sent.
func Build(ctx context.Context, image string, files map[string][]byte) error {
	var archive bytes.Buffer
	w := tar.NewWriter(&archive)
	folders := make(map[string]bool)
	now := time.Now()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		var parents []string
		for dir := path.Dir(name); dir != "." && !folders[dir]; dir = path.Dir(dir) {
			folders[dir] = true
			parents = append(parents, dir)
		}
		for _, dir := range slices.Backward(parents) {
			if err := w.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: dir + "/", Mode: 0o755, ModTime: now}); err != nil {
				return err
			}
		}
		mode := int64(0o644)
		if bytes.HasPrefix(files[name], []byte("#!")) {
			mode = 0o755
		}
		if err := w.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: mode, ModTime: now, Size: int64(len(files[name]))}); err != nil {
			return err
		}
		if _, err := w.Write(files[name]); err != nil {
			return err
		}
	}
	if err := w.Close(); err != nil {
		return err
	}
	_, err := command(ctx, &archive, "build", "--quiet", "--force-rm", "--tag", image, "-")
	return err
}

// Pull downloads an image.
func Pull(ctx context.Context, image string) error {
	_, err := command(ctx, nil, "pull", "--quiet", image)
	return err
}

// HasImage reports whether an image is on this computer.
func HasImage(ctx context.Context, image string) (bool, error) {
	_, err := command(ctx, nil, "image", "inspect", "--format", "{{.Id}}", image)
	if other, ok := errors.AsType[*Error](err); ok && strings.Contains(strings.ToLower(other.Detail), "no such image") {
		return false, nil
	}
	return err == nil, err
}

// Container describes a container to start.
type Container struct {
	Image    string
	Name     string
	Hostname string
	Ports    []int
	Role     Role

	// Cluster is the container whose network this one joins. It then takes the
	// host name and the ports of that container.
	Cluster string
}

func (c Container) args() []string {
	args := append([]string{"run", "--detach", "--name", c.Name, "--label", Label + "=" + string(c.Role)}, restrictions...)
	if c.Cluster != "" {
		return append(args, "--network", "container:"+c.Cluster, c.Image)
	}
	return append(append(args, c.network()...), c.Image)
}

func (c Container) network() []string {
	args := []string{"--hostname", c.Hostname}
	for _, port := range c.Ports {
		args = append(args, "--publish", fmt.Sprintf("127.0.0.1::%d", port))
	}
	return args
}

// clusterArgs starts the cluster of a Kubernetes scenario. It needs privileges
// to create containers, so it must only receive the image of LeetOps.
func (c Container) clusterArgs() []string {
	args := []string{
		"run", "--detach", "--name", c.Name, "--label", Label + "=" + string(c.Role),
		"--privileged",
		"--tmpfs=/run",
		"--pull=never",
		"--restart=no",
		"--no-healthcheck",
		"--memory=1g",
		"--memory-swap=1g",
		"--cpus=1",
		"--pids-limit=2048",
		"--log-driver=json-file",
		"--log-opt=max-size=10m",
	}
	return append(append(args, c.network()...), c.Image)
}

// Run starts a container with the fixed restrictions and returns its id.
func Run(ctx context.Context, c Container) (string, error) { return run(ctx, c.Name, c.args()) }

// RunCluster starts the cluster of a Kubernetes scenario and returns its id.
func RunCluster(ctx context.Context, c Container) (string, error) {
	return run(ctx, c.Name, c.clusterArgs())
}

func run(ctx context.Context, name string, args []string) (string, error) {
	id, err := command(ctx, nil, args...)
	if err != nil {
		// A container that could not start still exists.
		_ = Remove(context.WithoutCancel(ctx), name)
	}
	return id, err
}

// Running reports whether a container exists and is running.
func Running(ctx context.Context, id string) (bool, error) {
	state, err := command(ctx, nil, "container", "inspect", "--format", "{{.State.Running}}", id)
	if other, ok := errors.AsType[*Error](err); ok && strings.Contains(strings.ToLower(other.Detail), "no such container") {
		return false, nil
	}
	return state == "true", err
}

// HostPort returns the port of this computer that leads to a container port.
func HostPort(ctx context.Context, id string, port int) (int, error) {
	out, err := command(ctx, nil, "port", id, strconv.Itoa(port)+"/tcp")
	if err != nil {
		return 0, err
	}
	first, _, _ := strings.Cut(out, "\n")
	return strconv.Atoi(first[strings.LastIndex(first, ":")+1:])
}

// Exec runs a command inside a container and returns its exit status.
func Exec(ctx context.Context, id string, stdin io.Reader, args ...string) (int, error) {
	options := []string{"exec"}
	if stdin != nil {
		options = append(options, "--interactive")
	}
	cmd := exec.CommandContext(ctx, "docker", append(append(options, id), args...)...) //nolint:gosec // arguments are never read by a shell
	cmd.Stdin = stdin
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if status, ok := errors.AsType[*exec.ExitError](err); ok {
		return status.ExitCode(), nil
	}
	if err != nil {
		return 0, explain(err, "")
	}
	return 0, nil
}

// Output runs a command in a container and returns what it printed.
func Output(ctx context.Context, id string, stdin io.Reader, args ...string) (string, error) {
	return command(ctx, stdin, append([]string{"exec", "--interactive", id}, args...)...)
}

// Stream runs a command in a container and returns its output while it runs.
// The output ends when the context is cancelled.
func Stream(ctx context.Context, id string, args ...string) (io.Reader, error) {
	cmd := exec.CommandContext(ctx, "docker", append([]string{"exec", id}, args...)...) //nolint:gosec // arguments are never read by a shell
	out, in := io.Pipe()
	cmd.Stdout = in
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return nil, explain(err, "")
	}
	go func() { _ = in.CloseWithError(cmd.Wait()) }()
	return out, nil
}

// Shell opens an interactive shell inside a container and waits for it to end.
func Shell(id, tools string) error {
	const script = `[ "$0" = sh ] || PATH=$PATH:$0; if command -v bash >/dev/null 2>&1; then exec bash; else exec sh; fi`
	cmd := exec.Command("docker", "exec", "--interactive", "--tty", id, "sh", "-c", script, cmp.Or(tools, "sh")) //nolint:gosec // the id comes from docker
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		return nil // the status of the last command the player ran
	}
	return err
}

// Containers returns the ids of the containers with a role, running or not.
func Containers(ctx context.Context, role Role) ([]string, error) {
	out, err := command(ctx, nil, "ps", "--all", "--quiet", "--no-trunc", "--filter", "label="+Label+"="+string(role))
	return strings.Fields(out), err
}

// Remove deletes a container and its anonymous volumes. It is not an error if
// the container does not exist.
func Remove(ctx context.Context, id string) error {
	_, err := command(ctx, nil, "rm", "--force", "--volumes", id)
	if other, ok := errors.AsType[*Error](err); ok && strings.Contains(strings.ToLower(other.Detail), "no such container") {
		return nil
	}
	return err
}

// RemoveImage deletes an image. It is not an error if something else uses it or
// if it does not exist.
func RemoveImage(ctx context.Context, image string) error {
	_, err := command(ctx, nil, "image", "rm", image)
	if _, ok := errors.AsType[*Error](err); ok {
		return nil
	}
	return err
}
