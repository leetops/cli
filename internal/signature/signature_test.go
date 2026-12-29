package signature

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/sigstore/sigstore-go/pkg/root"
)

// The sample was made by a GitHub Actions workflow, like the signatures of
// LeetOps, and comes from the tests of sigstore-go.
const sampleDigest = "sha512:46d4e2f74c4877316640000a6fdf8a8b59f1e0847667973e9859f774dd31b8f1e0937813b777fb66a2ac67d50540fe34640966eee9fc2ccca387082b4c85cd3c"

var sampleSigner = Signer{
	Issuer:   "https://token.actions.githubusercontent.com",
	Workflow: "https://github.com/sigstore/sigstore-js/.github/workflows/release.yml@refs/heads/main",
}

func sample(t *testing.T) ([]byte, root.TrustedMaterial) {
	t.Helper()
	data, err := os.ReadFile("testdata/provenance.sigstore.json")
	if err != nil {
		t.Fatal(err)
	}
	keys, err := root.NewTrustedRootFromPath("testdata/trusted-root.json")
	if err != nil {
		t.Fatal(err)
	}
	return data, keys
}

func TestVerifyAny(t *testing.T) {
	good, keys := sample(t)
	otherBranch := sampleSigner
	otherBranch.Workflow = strings.Replace(sampleSigner.Workflow, "heads/main", "heads/beta", 1)
	longer := sampleSigner
	longer.Workflow = strings.TrimSuffix(sampleSigner.Workflow, "n")
	otherIssuer := sampleSigner
	otherIssuer.Issuer = "https://accounts.google.com"
	changed := []byte(strings.Replace(string(good), `"payload":"eyJ`, `"payload":"eyK`, 1))
	if string(changed) == string(good) {
		changed = []byte(strings.Replace(string(good), `"payload": "eyJ`, `"payload": "eyK`, 1))
	}
	if string(changed) == string(good) {
		t.Fatal("the sample did not change")
	}

	for name, tc := range map[string]struct {
		bundles [][]byte
		digest  string
		signer  Signer
		ok      bool
	}{
		"good":                    {[][]byte{good}, sampleDigest, sampleSigner, true},
		"good after a bad one":    {[][]byte{[]byte("{}"), good}, sampleDigest, sampleSigner, true},
		"none":                    {nil, sampleDigest, sampleSigner, false},
		"other image":             {[][]byte{good}, strings.Replace(sampleDigest, "46d4", "46d5", 1), sampleSigner, false},
		"no digest":               {[][]byte{good}, "", sampleSigner, false},
		"changed":                 {[][]byte{changed}, sampleDigest, sampleSigner, false},
		"other workflow":          {[][]byte{good}, sampleDigest, Publisher, false},
		"other branch":            {[][]byte{good}, sampleDigest, otherBranch, false},
		"beginning of the name":   {[][]byte{good}, sampleDigest, longer, false},
		"other identity provider": {[][]byte{good}, sampleDigest, otherIssuer, false},
		"not a signature":         {[][]byte{[]byte("<html>")}, sampleDigest, sampleSigner, false},
	} {
		if err := verifyAny(tc.bundles, tc.digest, tc.signer, keys); (err == nil) != tc.ok {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func digestOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// The answers have the format that cosign 3.1.7 stores, and the sign in is the
// one of GHCR.
func TestBundles(t *testing.T) {
	const image, bundle = "sha256:aaaa", `{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json"}`
	manifest := `{"schemaVersion":2,"layers":[{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json","digest":"` + digestOf(bundle) + `"}]}`
	index := `{"schemaVersion":2,"manifests":[
		{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"sha256:bbbb","artifactType":"application/spdx+json"},
		{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"` + digestOf(manifest) + `","artifactType":"application/vnd.dev.sigstore.bundle.v0.3+json"}]}`

	for name, tc := range map[string]struct {
		referrers bool
		change    map[string]string // other answers, by path
		want      string            // part of the error
		none      bool
	}{
		"referrers API": {referrers: true},
		"tag":           {},
		"not signed":    {change: map[string]string{"manifests/sha256-aaaa": ""}, none: true},
		"other blob":    {change: map[string]string{"blobs/" + digestOf(bundle): "{}"}, want: "other content"},
		"bad list":      {change: map[string]string{"manifests/sha256-aaaa": "<html>"}, want: "list of signatures"},
		"huge blob":     {change: map[string]string{"blobs/" + digestOf(bundle): strings.Repeat("a", maxSize+1)}, want: "too large"},
	} {
		t.Run(name, func(t *testing.T) {
			answers := map[string]string{
				"manifests/" + digestOf(manifest): manifest,
				"blobs/" + digestOf(bundle):       bundle,
			}
			if tc.referrers {
				answers["referrers/"+image] = index
			} else {
				answers["manifests/sha256-aaaa"] = index
			}
			for path, answer := range tc.change {
				answers[path] = answer
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/token" {
					if r.URL.Query().Get("scope") != "repository:leetops/x:pull" {
						t.Errorf("unexpected scope: %s", r.URL)
					}
					_, _ = w.Write([]byte(`{"token":"secret"}`))
					return
				}
				if r.Header.Get("Authorization") != "Bearer secret" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				answer := answers[strings.TrimPrefix(r.URL.Path, "/v2/leetops/x/")]
				if answer == "" {
					w.WriteHeader(http.StatusNotFound)
				}
				_, _ = w.Write([]byte(answer))
			}))
			defer server.Close()

			got, err := newRegistry(server.URL, "leetops/x").bundles(t.Context(), image)
			switch {
			case tc.none:
				if !errors.Is(err, ErrNone) {
					t.Errorf("got %v", err)
				}
			case tc.want != "":
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("got %v, want %q", err, tc.want)
				}
			case err != nil || len(got) != 1 || string(got[0]) != bundle:
				t.Errorf("got %q, %v", got, err)
			}
		})
	}
}

func TestVerifyNeedsADigest(t *testing.T) {
	for _, image := range []string{"ghcr.io/leetops/x:latest", "x@sha256:aa", ""} {
		if err := Verify(t.Context(), image, t.TempDir()); err == nil {
			t.Errorf("%q must be rejected", image)
		}
	}
}

func TestPrivateImage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	if _, err := newRegistry(server.URL, "leetops/x").bundles(t.Context(), "sha256:aaaa"); !errors.Is(err, ErrNotPublic) {
		t.Errorf("got %v", err)
	}
}
