// Package signature checks that an image was signed by the publish workflow of
// the LeetOps scenarios.
package signature

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/tuf"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

// ErrNone means that the image has no signature.
var ErrNone = errors.New("the image is not signed")

// ErrNotPublic means that the registry does not let everyone read the image.
var ErrNotPublic = errors.New("the image is not public")

// Signer is who must have signed an image.
type Signer struct {
	Issuer   string
	Workflow string
}

// Publisher is the publish workflow of leetops/scenarios on main.
var Publisher = Signer{
	Issuer:   "https://token.actions.githubusercontent.com",
	Workflow: "https://github.com/leetops/scenarios/.github/workflows/publish.yml@refs/heads/main",
}

// Verify checks an image named <registry>/<repository>@sha256:<digest>. It
// keeps the public keys of Sigstore in a folder.
func Verify(ctx context.Context, image, cacheDir string) error {
	name, digest, ok := strings.Cut(image, "@")
	host, repository, okName := strings.Cut(name, "/")
	if !ok || !okName {
		return errors.New("the image has no digest")
	}
	bundles, err := newRegistry("https://"+host, repository).bundles(ctx, digest)
	if err != nil {
		return err
	}
	return verifyWith(ctx, bundles, digest, Publisher, tuf.DefaultOptions().WithCachePath(cacheDir))
}

// VerifyFile checks a file with signatures that were downloaded before. It
// leaves nothing on the disk, because an administrator can be running it.
func VerifyFile(ctx context.Context, bundles [][]byte, digest string, signer Signer) error {
	return verifyWith(ctx, bundles, digest, signer, tuf.DefaultOptions().WithDisableLocalCache())
}

func verifyWith(ctx context.Context, bundles [][]byte, digest string, signer Signer, options *tuf.Options) error {
	keys, err := root.FetchTrustedRootWithOptions(options.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("download the public keys of Sigstore: %w", err)
	}
	return verifyAny(bundles, digest, signer, keys)
}

// verifyAny succeeds when one of the signatures is good. Anyone who can write
// in the registry can add other ones.
func verifyAny(bundles [][]byte, digest string, signer Signer, keys root.TrustedMaterial) error {
	if len(bundles) == 0 {
		return ErrNone
	}
	var errs []error
	for _, data := range bundles {
		err := verifyBundle(data, digest, signer, keys)
		if err == nil {
			return nil
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func verifyBundle(data []byte, digest string, signer Signer, keys root.TrustedMaterial) error {
	var b bundle.Bundle
	if err := b.UnmarshalJSON(data); err != nil {
		return fmt.Errorf("read the signature: %w", err)
	}
	algorithm, value, _ := strings.Cut(digest, ":")
	sum, err := hex.DecodeString(value)
	if err != nil || len(sum) == 0 {
		return errors.New("the digest is not valid")
	}
	identity, err := verify.NewShortCertificateIdentity(signer.Issuer, "", signer.Workflow, "")
	if err != nil {
		return err
	}
	verifier, err := verify.NewVerifier(keys,
		verify.WithSignedCertificateTimestamps(1),
		verify.WithTransparencyLog(1),
		verify.WithObserverTimestamps(1),
	)
	if err != nil {
		return err
	}
	_, err = verifier.Verify(&b, verify.NewPolicy(
		verify.WithArtifactDigest(algorithm, sum),
		verify.WithCertificateIdentity(identity),
	))
	return err
}
