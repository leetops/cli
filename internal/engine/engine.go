// Package engine starts scenarios and runs their checks.
package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"

	"github.com/leetops/cli/internal/docker"
	"github.com/leetops/cli/manifest"
)

const (
	checkTimeout = 5 * time.Second
	bodyLimit    = 1 << 20

	// silence is how long an open port may stay quiet before it counts as open.
	silence = 500 * time.Millisecond
)

// ErrStopped means that the container stopped by itself.
var ErrStopped = errors.New("the container stopped")

// Environment is a running scenario.
type Environment struct {
	Container string
	Ports     map[int]int // container port to port of this computer
}

// Start runs a container and finds its ports.
func Start(ctx context.Context, c docker.Container) (*Environment, error) {
	id, err := docker.Run(ctx, c)
	if err != nil {
		return nil, err
	}
	env, err := Attach(ctx, id, c.Ports)
	if err != nil {
		_ = docker.Remove(context.WithoutCancel(ctx), id)
		return nil, err
	}
	return env, nil
}

// Attach finds the ports of a container that is already running.
func Attach(ctx context.Context, id string, ports []int) (*Environment, error) {
	running, err := docker.Running(ctx, id)
	if err != nil {
		return nil, err
	}
	if !running {
		return nil, ErrStopped
	}
	env := &Environment{Container: id, Ports: make(map[int]int)}
	for _, port := range ports {
		if env.Ports[port], err = docker.HostPort(ctx, id, port); err != nil {
			return nil, err
		}
	}
	return env, nil
}

// Reason says why a check failed: the key of a text and its arguments.
type Reason struct {
	Key  string
	Args []any
}

// Result is the outcome of one check.
type Result struct {
	Name   string
	Passed bool
	Reason *Reason // nil when there is nothing useful to add
}

// Solved reports whether every check passed.
func Solved(results []Result) bool {
	for _, r := range results {
		if !r.Passed {
			return false
		}
	}
	return true
}

// Check runs the checks in order. A check that fails is a result, not an error.
func (e *Environment) Check(ctx context.Context, checks []manifest.Check) ([]Result, error) {
	results := make([]Result, 0, len(checks))
	for _, c := range checks {
		reason, err := e.check(ctx, c)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, err
		}
		result := Result{Name: c.Name, Passed: reason == nil}
		if reason != nil && reason.Key != "" {
			result.Reason = reason
		}
		results = append(results, result)
	}
	// An exec check cannot tell a failed command from a stopped container.
	if running, err := docker.Running(ctx, e.Container); err != nil || !running {
		return nil, errors.Join(err, ErrStopped)
	}
	return results, nil
}

// WaitSolved repeats the checks until all pass or the time is over, and
// returns the last results.
func (e *Environment) WaitSolved(ctx context.Context, checks []manifest.Check, limit time.Duration) ([]Result, error) {
	deadline := time.Now().Add(limit)
	for {
		results, err := e.Check(ctx, checks)
		if err != nil || Solved(results) || time.Now().After(deadline) {
			return results, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// check returns nil when the check passes.
func (e *Environment) check(ctx context.Context, c manifest.Check) (*Reason, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	timeout := &Reason{Key: "check.timeout", Args: []any{"seconds", int(checkTimeout.Seconds())}}
	switch {
	case c.HTTP != nil:
		return checkHTTP(ctx, *c.HTTP, e.Ports[c.HTTP.Port], timeout), nil
	case c.TCP != nil:
		return checkTCP(ctx, c.TCP.Port, e.Ports[c.TCP.Port], timeout), nil
	case c.Exec != nil:
		status, err := docker.Exec(ctx, e.Container, nil, c.Exec.Command...)
		if errors.Is(err, context.DeadlineExceeded) {
			return timeout, nil
		}
		if err != nil {
			return nil, err
		}
		if status != 0 {
			return &Reason{}, nil
		}
		return nil, nil
	}
	return nil, errors.New("the check has no type")
}

func checkHTTP(ctx context.Context, c manifest.HTTPCheck, hostPort int, timeout *Reason) *Reason {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d%s", hostPort, c.Path), nil)
	if err != nil {
		return &Reason{Key: "check.no_response", Args: []any{"port", c.Port}}
	}
	req.Host = "localhost"
	client := &http.Client{
		// A container must not send requests of this computer to other places,
		// neither with a redirect nor through a proxy.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
	}
	resp, err := client.Do(req)
	if err != nil {
		return networkReason(err, c.Port, timeout)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != c.Status {
		return &Reason{Key: "check.status", Args: []any{"got", resp.StatusCode, "want", c.Status}}
	}
	if c.Contains == "" {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, bodyLimit))
	if err != nil {
		return networkReason(err, c.Port, timeout)
	}
	if !bytes.Contains(body, []byte(c.Contains)) {
		return &Reason{Key: "check.contains"}
	}
	return nil
}

// checkTCP connects and then waits for a moment. Docker accepts connections for
// a published port even when nothing listens inside the container, and closes
// them at once, so connecting is not enough.
func checkTCP(ctx context.Context, port, hostPort int, timeout *Reason) *Reason {
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", hostPort))
	if err != nil {
		return networkReason(err, port, timeout)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetReadDeadline(time.Now().Add(silence)); err != nil {
		return networkReason(err, port, timeout)
	}
	_, err = conn.Read(make([]byte, 1))
	if netErr, ok := errors.AsType[net.Error](err); err == nil || ok && netErr.Timeout() {
		return nil
	}
	return networkReason(err, port, timeout)
}

func networkReason(err error, port int, timeout *Reason) *Reason {
	netErr, ok := errors.AsType[net.Error](err)
	switch {
	case errors.Is(err, context.DeadlineExceeded) || ok && netErr.Timeout():
		return timeout
	case errors.Is(err, io.EOF), errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE),
		strings.Contains(err.Error(), "server closed idle connection"),  // closed before the request was sent
		strings.Contains(err.Error(), "actively refused"),               // Windows
		strings.Contains(err.Error(), "connection was forcibly closed"), // Windows
		strings.Contains(err.Error(), "connection was aborted"):         // Windows
		return &Reason{Key: "check.refused", Args: []any{"port", port}}
	}
	return &Reason{Key: "check.no_response", Args: []any{"port", port}}
}

// Solve runs the reference solution inside the container and returns its exit
// status.
func (e *Environment) Solve(ctx context.Context, solution []byte) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	const script = `f=$(mktemp) && cat >"$f" && chmod 700 "$f" && "$f" </dev/null; s=$?; rm -f "$f"; exit $s`
	return docker.Exec(ctx, e.Container, bytes.NewReader(solution), "sh", "-c", script)
}
