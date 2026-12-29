package docker

import (
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestContainerArguments(t *testing.T) {
	args := Container{Image: "image", Name: "name", Hostname: "host", Ports: []int{80, 443}, Role: Play}.args()
	for _, want := range []string{
		"--cap-drop=ALL", "--security-opt=no-new-privileges", "--memory=512m", "--memory-swap=512m",
		"--cpus=1", "--pids-limit=256", "--pull=never", "127.0.0.1::80", "127.0.0.1::443", Label + "=play",
	} {
		if !slices.Contains(args, want) {
			t.Errorf("missing %s", want)
		}
	}
	if args[len(args)-1] != "image" {
		t.Error("the image must be the last argument")
	}
	for _, arg := range args {
		for _, bad := range []string{"--privileged", "--volume", "--mount", "--network", "--pid=", "--device", "docker.sock"} {
			if strings.HasPrefix(arg, bad) {
				t.Errorf("unexpected argument %s", arg)
			}
		}
	}
}

// The container of the player joins the cluster without getting its privileges.
func TestClusterArguments(t *testing.T) {
	c := Container{Image: "image", Name: "name", Hostname: "host", Ports: []int{80}, Role: Play}
	cluster := c.clusterArgs()
	for _, want := range []string{"--privileged", "--memory=1g", "--pull=never", "127.0.0.1::80", "host"} {
		if !slices.Contains(cluster, want) {
			t.Errorf("missing %s", want)
		}
	}
	c.Cluster = "id"
	player := c.args()
	if !slices.Contains(player, "container:id") || !slices.Contains(player, "--cap-drop=ALL") {
		t.Errorf("unexpected arguments %q", player)
	}
	for _, bad := range []string{"--privileged", "--publish", "--hostname"} {
		if slices.Contains(player, bad) {
			t.Errorf("unexpected argument %s", bad)
		}
	}
}

func TestExplain(t *testing.T) {
	failure := errors.New("exit status 1")
	for text, want := range map[string]error{
		"Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?":           ErrStopped,
		"failed to connect to the docker API at unix:///x; check if the path is correct and if the daemon is running": ErrStopped,
		"permission denied while trying to connect to the Docker daemon socket":                                       ErrPermission,
		"write /x: no space left on device":                               ErrSpace,
		"Bind for 127.0.0.1:80 failed: port is already allocated":         ErrPort,
		"Get https://ghcr.io/v2/: dial tcp: lookup ghcr.io: no such host": ErrNetwork,
	} {
		if err := explain(failure, text); !errors.Is(err, want) {
			t.Errorf("%q: got %v", text, err)
		}
	}
	if err := explain(&exec.Error{Name: "docker", Err: exec.ErrNotFound}, ""); !errors.Is(err, ErrMissing) {
		t.Errorf("got %v", err)
	}
	if other, ok := errors.AsType[*Error](explain(failure, strings.Repeat("x\n", 50))); !ok || strings.Count(other.Detail, "x") != 25 {
		t.Error("a long detail must keep its last lines")
	}
}
