// Package catalog reads the published scenarios from an address or a folder.
package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/leetops/cli/internal/store"
	"github.com/leetops/cli/scenario"
)

// Default is where the publish workflow leaves the generated files.
const Default = "https://leetops.github.io/scenarios"

const (
	timeout   = 15 * time.Second
	sizeLimit = 5 << 20
)

// Problems with their own message.
var (
	ErrAddress     = errors.New("the address is not valid")
	ErrUnreachable = errors.New("the catalog cannot be reached")
	// ErrUnavailable means that the server answered, but without a catalog.
	ErrUnavailable = errors.New("not available")
	ErrNotFound    = errors.New("the scenario does not exist")
	ErrLocalImage  = errors.New("the catalog cannot use local images")
)

// InvalidError means that the catalog has a file that cannot be used.
type InvalidError struct{ Err error }

func (e *InvalidError) Error() string { return "invalid catalog: " + e.Err.Error() }
func (e *InvalidError) Unwrap() error { return e.Err }

// Catalog is a source of scenarios.
type Catalog struct {
	Address string

	// Offline is set when the last answer came from the saved copy.
	Offline bool

	folder string
	url    *url.URL
	cache  string
}

// Open prepares a catalog. The address is https, http on this computer, or a
// folder.
func Open(address, cacheDir string) (*Catalog, error) {
	c := &Catalog{Address: address}
	if !strings.Contains(address, "://") {
		info, err := os.Stat(address)
		if err != nil || !info.IsDir() {
			return nil, ErrAddress
		}
		c.folder = address
		return c, nil
	}
	u, err := url.Parse(strings.TrimRight(address, "/"))
	if err != nil || u.Host == "" || u.Scheme != "https" && (u.Scheme != "http" || !isLoopback(u)) {
		return nil, ErrAddress
	}
	c.url = u
	sum := sha256.Sum256([]byte(u.String()))
	c.cache = filepath.Join(cacheDir, hex.EncodeToString(sum[:8]))
	return c, nil
}

func isLoopback(u *url.URL) bool {
	ip := net.ParseIP(u.Hostname())
	return u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
}

// Local reports whether the catalog is on this computer.
func (c *Catalog) Local() bool { return c.url == nil || isLoopback(c.url) }

// Index returns the list of scenarios.
func (c *Catalog) Index(ctx context.Context) (*scenario.Index, error) {
	return get(ctx, c, "index.json", scenario.ParseIndex)
}

// Scenario returns one scenario by number.
func (c *Catalog) Scenario(ctx context.Context, id string) (*scenario.Published, error) {
	if !scenario.IsID(id) {
		return nil, ErrNotFound
	}
	return get(ctx, c, "scenarios/"+id+".json", func(data []byte) (*scenario.Published, error) {
		p, err := scenario.ParsePublished(data)
		if err != nil {
			return nil, err
		}
		if p.ID != id {
			return nil, fmt.Errorf("the file of %s has the number %s", id, p.ID)
		}
		if scenario.IsLocalImage(p.Image) && !c.Local() {
			return nil, ErrLocalImage
		}
		return p, nil
	})
}

// get reads and validates a file. Only valid files are saved.
func get[T any](ctx context.Context, c *Catalog, name string, parse func([]byte) (*T, error)) (*T, error) {
	c.Offline = false
	data, err := c.read(ctx, name)
	saved := filepath.Join(c.cache, filepath.FromSlash(name))
	if errors.Is(err, ErrUnreachable) && c.cache != "" {
		if copied, readErr := os.ReadFile(saved); readErr == nil { //nolint:gosec // the name is an index or a number
			data, err = copied, nil
			c.Offline = true
		}
	}
	if err != nil {
		return nil, err
	}
	v, err := parse(data)
	if errors.Is(err, ErrLocalImage) {
		return nil, err
	}
	if err != nil {
		return nil, &InvalidError{err}
	}
	if c.cache != "" && !c.Offline {
		// The copy is a convenience: without it, only offline use is lost.
		_ = store.WriteFile(saved, data)
	}
	return v, nil
}

func unavailable(status int) error {
	return fmt.Errorf("%w: %w: status %d", ErrUnreachable, ErrUnavailable, status)
}

func (c *Catalog) read(ctx context.Context, name string) ([]byte, error) {
	if c.url == nil {
		data, err := os.ReadFile(filepath.Join(c.folder, filepath.FromSlash(name)))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNotFound
		}
		return data, err
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url.JoinPath(name).String(), nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if next.URL.Scheme != "https" || len(via) > 5 {
			return errors.New("redirect refused")
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotFound && name == "index.json":
		return nil, unavailable(resp.StatusCode) // there is no catalog
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case resp.StatusCode != http.StatusOK:
		return nil, unavailable(resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, sizeLimit+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	if len(data) > sizeLimit {
		return nil, &InvalidError{errors.New("the file is too large")}
	}
	return data, nil
}
