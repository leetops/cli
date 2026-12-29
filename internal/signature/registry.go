package signature

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	bundleType    = "application/vnd.dev.sigstore.bundle"
	indexType     = "application/vnd.oci.image.index.v1+json"
	manifestType  = "application/vnd.oci.image.manifest.v1+json"
	maxSignatures = 10
	maxSize       = 1 << 20
	timeout       = 15 * time.Second
)

var errNotFound = errors.New("not found")

// registry reads the signatures that cosign stores next to an image.
type registry struct {
	address    string
	repository string
	client     *http.Client
	token      string
}

func newRegistry(address, repository string) *registry {
	return &registry{address: address, repository: repository, client: &http.Client{Timeout: timeout}}
}

type descriptor struct {
	MediaType    string `json:"mediaType"`
	ArtifactType string `json:"artifactType"`
	Digest       string `json:"digest"`
}

// bundles returns the signatures of an image, without checking them.
func (r *registry) bundles(ctx context.Context, digest string) ([][]byte, error) {
	if err := r.login(ctx); err != nil {
		return nil, err
	}
	// Registries without the referrers API, like GHCR, use a tag instead.
	data, err := r.get(ctx, "referrers/"+digest, indexType)
	if errors.Is(err, errNotFound) {
		data, err = r.get(ctx, "manifests/"+strings.Replace(digest, ":", "-", 1), indexType)
	}
	if errors.Is(err, errNotFound) {
		return nil, ErrNone
	}
	if err != nil {
		return nil, err
	}
	var index struct {
		Manifests []descriptor `json:"manifests"`
	}
	if err := json.Unmarshal(data, &index); err != nil {
		return nil, fmt.Errorf("read the list of signatures: %w", err)
	}

	var out [][]byte
	for _, entry := range index.Manifests {
		if !strings.HasPrefix(entry.ArtifactType, bundleType) || len(out) == maxSignatures {
			continue
		}
		if data, err = r.getDigest(ctx, "manifests/", entry.Digest, manifestType); err != nil {
			return nil, err
		}
		var manifest struct {
			Layers []descriptor `json:"layers"`
		}
		if err := json.Unmarshal(data, &manifest); err != nil {
			return nil, fmt.Errorf("read a signature: %w", err)
		}
		if len(manifest.Layers) != 1 || !strings.HasPrefix(manifest.Layers[0].MediaType, bundleType) {
			continue
		}
		if data, err = r.getDigest(ctx, "blobs/", manifest.Layers[0].Digest, "*/*"); err != nil {
			return nil, err
		}
		out = append(out, data)
	}
	return out, nil
}

// login gets a token to read a public repository, if the registry asks for it.
func (r *registry) login(ctx context.Context) error {
	resp, err := r.do(ctx, r.address+"/v2/", "*/*")
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		return nil
	}
	query := url.Values{"service": {strings.TrimPrefix(r.address, "https://")}, "scope": {"repository:" + r.repository + ":pull"}}
	data, err := r.read(ctx, r.address+"/token?"+query.Encode(), "application/json")
	if err != nil {
		return fmt.Errorf("sign in to the registry: %w", err)
	}
	var answer struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return fmt.Errorf("sign in to the registry: %w", err)
	}
	r.token = answer.Token
	return nil
}

func (r *registry) get(ctx context.Context, path, accept string) ([]byte, error) {
	return r.read(ctx, r.address+"/v2/"+r.repository+"/"+path, accept)
}

// getDigest also checks that the content is the one that was asked for.
func (r *registry) getDigest(ctx context.Context, path, digest, accept string) ([]byte, error) {
	data, err := r.get(ctx, path+url.PathEscape(digest), accept)
	if err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(data); digest != "sha256:"+hex.EncodeToString(sum[:]) {
		return nil, errors.New("the registry sent other content")
	}
	return data, nil
}

func (r *registry) read(ctx context.Context, address, accept string) ([]byte, error) {
	resp, err := r.do(ctx, address, accept)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, errNotFound
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, ErrNotPublic
	default:
		return nil, fmt.Errorf("the registry answered with status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err == nil && len(data) > maxSize {
		err = errors.New("the answer of the registry is too large")
	}
	return data, err
}

func (r *registry) do(ctx context.Context, address, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	return r.client.Do(req)
}
