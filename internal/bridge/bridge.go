// Package bridge lets the player run some commands of LeetOps from the shell of
// a scenario. The container only sends lines of text through a named pipe: it
// gets no network, volume or access to Docker for this.
package bridge

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/leetops/cli/internal/docker"
)

const (
	// The content of a container is not trusted, so what it can ask is limited.
	maxCommands = 4
	maxLine     = 1024

	sendTimeout = 10 * time.Second
)

//go:embed helper.sh
var helper []byte

// Handler runs a command of the player and returns its exit status.
type Handler func(ctx context.Context, words []string, in io.Reader, out io.Writer) int

// Bridge serves one shell.
type Bridge struct {
	// Dir is the folder of the container that has the leetops command.
	Dir string

	container string
	handle    Handler
	cancel    context.CancelFunc
	done      sync.WaitGroup
}

// Open installs the leetops command in a temporary folder of the container.
func Open(ctx context.Context, container string, handle Handler) (*Bridge, error) {
	const install = `dir=$(mktemp -d) && mkfifo "$dir/requests" && cat >"$dir/leetops" && chmod 755 "$dir/leetops" && echo "$dir"`
	dir, err := docker.Output(ctx, container, bytes.NewReader(helper), "sh", "-c", install)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(dir, "/") || strings.ContainsAny(dir, ":\n") {
		return nil, errors.New("the container gave a folder that is not valid")
	}

	ctx, cancel := context.WithCancel(ctx)
	b := &Bridge{Dir: dir, container: container, handle: handle, cancel: cancel}
	// The pipe is opened to read and write, so it does not end between requests.
	const listen = `echo $$ >"$0/pid"; exec <>"$0/requests"; while IFS= read -r line; do printf '%s\n' "$line"; done`
	requests, err := docker.Stream(ctx, container, "sh", "-c", listen, dir)
	if err != nil {
		cancel()
		return nil, err
	}
	b.done.Go(func() { b.serve(ctx, requests) })
	return b, nil
}

// Close stops the commands and removes the folder.
func (b *Bridge) Close() {
	b.cancel()
	b.done.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), sendTimeout)
	defer cancel()
	_, _ = docker.Exec(ctx, b.container, nil, "sh", "-c", `kill "$(cat "$0/pid")"; rm -rf "$0"`, b.Dir)
}

// serve reads lines like "<process> run check". The process of the helper
// identifies the command.
func (b *Bridge) serve(ctx context.Context, requests io.Reader) {
	running := make(map[int]*console)
	var mutex sync.Mutex
	lines := bufio.NewScanner(requests)
	lines.Buffer(make([]byte, 0, maxLine), maxLine)
	for lines.Scan() {
		process, rest, _ := strings.Cut(lines.Text(), " ")
		kind, text, _ := strings.Cut(rest, " ")
		id, err := strconv.Atoi(process)
		if err != nil || id <= 0 {
			continue
		}
		mutex.Lock()
		c, count := running[id], len(running)
		mutex.Unlock()
		switch {
		case kind == "run" && c == nil && count < maxCommands:
			commandCtx, cancel := context.WithCancel(ctx)
			c = &console{ctx: commandCtx, cancel: cancel, bridge: b, id: id, input: make(chan string, 1)}
			mutex.Lock()
			running[id] = c
			mutex.Unlock()
			b.done.Go(func() {
				defer cancel()
				status := b.handle(commandCtx, strings.Fields(text), c, &c.out)
				mutex.Lock()
				delete(running, id)
				mutex.Unlock()
				// The helper waits for this even when the command was cancelled.
				_ = c.send(ctx, strconv.Itoa(status))
			})
		case kind == "run" && c == nil:
			_ = (&console{bridge: b, id: id}).send(ctx, "1") // too many at once
		case kind == "in" && c != nil:
			select {
			case c.input <- text + "\n":
			default: // it did not ask
			}
		case kind == "end" && c != nil:
			c.cancel()
		}
	}
}

// console is the terminal of the player, seen from a command.
type console struct {
	ctx    context.Context //nolint:containedctx // a read has no other way to end
	cancel context.CancelFunc
	bridge *Bridge
	id     int
	out    bytes.Buffer
	input  chan string
	line   strings.Reader
}

// Read shows what was printed until now and waits for a line of the player.
func (c *console) Read(p []byte) (int, error) {
	if c.line.Len() == 0 {
		if err := c.send(c.ctx, "ask"); err != nil {
			return 0, err
		}
		select {
		case line := <-c.input:
			c.line.Reset(line)
		case <-c.ctx.Done():
			return 0, c.ctx.Err()
		}
	}
	return c.line.Read(p)
}

// send gives the helper what was printed and what to do next.
func (c *console) send(ctx context.Context, state string) error {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	message := io.MultiReader(strings.NewReader(state+"\n"), bytes.NewReader(c.out.Bytes()))
	// Without its reader, a pipe would wait for ever.
	const deliver = `[ -p "$0" ] && exec timeout 10 sh -c 'cat >"$0"' "$0"`
	status, err := docker.Exec(ctx, c.bridge.container, message, "sh", "-c", deliver, c.bridge.Dir+"/"+strconv.Itoa(c.id))
	c.out.Reset()
	if err == nil && status != 0 {
		err = errors.New("the player left")
	}
	return err
}
