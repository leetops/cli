package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/leetops/cli/manifest"
)

var timeout = &Reason{Key: "check.timeout"}

func key(r *Reason) string {
	if r == nil {
		return ""
	}
	return r.Key
}

func TestCheckHTTP(t *testing.T) {
	leaked := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked = true }))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte("all ok on " + r.Host))
		case "/redirect":
			http.Redirect(w, r, other.URL, http.StatusFound)
		case "/hang":
			panic(http.ErrAbortHandler)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		check manifest.HTTPCheck
		want  string
	}{
		{manifest.HTTPCheck{Path: "/ok", Status: 200}, ""},
		{manifest.HTTPCheck{Path: "/ok", Status: 200, Contains: "ok on localhost"}, ""},
		{manifest.HTTPCheck{Path: "/ok", Status: 200, Contains: "no"}, "check.contains"},
		{manifest.HTTPCheck{Path: "/x", Status: 200}, "check.status"},
		{manifest.HTTPCheck{Path: "/x", Status: 404}, ""},
		{manifest.HTTPCheck{Path: "/redirect", Status: 302}, ""},
		{manifest.HTTPCheck{Path: "/redirect", Status: 200}, "check.status"},
		{manifest.HTTPCheck{Path: "/hang", Status: 200}, "check.refused"},
	} {
		if got := key(checkHTTP(t.Context(), tc.check, port, timeout)); got != tc.want {
			t.Errorf("%+v: got %q, want %q", tc.check, got, tc.want)
		}
	}
	if leaked {
		t.Error("a redirect was followed")
	}
}

// listen accepts connections and passes them to handle.
func listen(t *testing.T, handle func(net.Conn)) int {
	t.Helper()
	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go handle(conn)
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port
}

func TestCheckTCP(t *testing.T) {
	quiet := listen(t, func(c net.Conn) { time.Sleep(3 * silence); _ = c.Close() })
	banner := listen(t, func(c net.Conn) { _, _ = c.Write([]byte("220 hi\r\n")); _ = c.Close() })
	// What Docker does when nothing listens inside the container.
	closed := listen(t, func(c net.Conn) { _ = c.Close() })
	for name, tc := range map[string]struct {
		port int
		want string
	}{
		"quiet": {quiet, ""}, "banner": {banner, ""}, "closed": {closed, "check.refused"}, "nothing": {1, "check.refused"},
	} {
		if got := key(checkTCP(t.Context(), 80, tc.port, timeout)); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

// The connection may close before, during or after the request is sent. The
// player must read the same reason every time.
func TestCheckHTTPClosedPort(t *testing.T) {
	closed := listen(t, func(c net.Conn) { _ = c.Close() })
	for range 300 {
		if got := key(checkHTTP(t.Context(), manifest.HTTPCheck{Path: "/", Status: 200}, closed, timeout)); got != "check.refused" {
			t.Fatalf("got %q", got)
		}
	}
}

func TestNetworkReason(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&url.Error{Err: io.EOF}, "check.refused"},
		{&url.Error{Err: syscall.EPIPE}, "check.refused"},
		{&url.Error{Err: errors.New("http: server closed idle connection")}, "check.refused"},
		{&url.Error{Err: errors.New("malformed HTTP response")}, "check.no_response"},
		{&url.Error{Err: context.DeadlineExceeded}, "check.timeout"},
	} {
		if got := key(networkReason(tc.err, 80, timeout)); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.err, got, tc.want)
		}
	}
}
