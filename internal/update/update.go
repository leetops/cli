// Package update finds and installs new versions of the CLI.
package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/leetops/cli/internal/signature"
)

// Page is where a person can download the files.
const Page = "https://github.com/leetops/cli/releases"

const (
	defaultAddress = "https://api.github.com/repos/leetops/cli/releases?per_page=20"
	workflow       = "https://github.com/leetops/cli/.github/workflows/release.yml@refs/tags/"
	provenance     = "provenance.sigstore.json"

	maxList    = 4 << 20
	maxArchive = 64 << 20
	maxProgram = 128 << 20
)

// ErrPermission means that this user cannot replace the program.
var ErrPermission = errors.New("no permission to replace the program")

// Release is a published version for this system.
type Release struct {
	Version string // without the v

	archive    string
	provenance string
}

// Source is where the releases come from.
type Source struct {
	Address string
	Client  *http.Client
	// Verify checks the signatures of a file. Tests replace it.
	Verify func(ctx context.Context, bundles [][]byte, digest string, signer signature.Signer) error
}

// GitHub returns the releases of leetops/cli.
func GitHub() *Source {
	return &Source{
		Address: defaultAddress,
		Client:  &http.Client{Timeout: 5 * time.Minute},
		Verify:  signature.VerifyFile,
	}
}

// Newer reports whether a version comes after another one.
func Newer(version, than string) bool {
	return semver.IsValid("v"+version) && semver.Compare("v"+version, "v"+than) > 0
}

func archiveName(version string) string {
	extension := "tar.gz"
	if runtime.GOOS == "windows" {
		extension = "zip"
	}
	return fmt.Sprintf("leetops_%s_%s_%s.%s", version, runtime.GOOS, runtime.GOARCH, extension)
}

// Latest returns the newest release for this system, or nil if there is none.
func (s *Source) Latest(ctx context.Context) (*Release, error) {
	data, err := s.get(ctx, s.Address, maxList)
	if err != nil {
		return nil, err
	}
	var releases []struct {
		Tag    string `json:"tag_name"`
		Draft  bool   `json:"draft"`
		Assets []struct {
			Name    string `json:"name"`
			Address string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(data, &releases); err != nil {
		return nil, fmt.Errorf("read the list of releases: %w", err)
	}
	var latest *Release
	for _, r := range releases {
		version, ok := strings.CutPrefix(r.Tag, "v")
		if !ok || r.Draft || latest != nil && !Newer(version, latest.Version) || !semver.IsValid(r.Tag) {
			continue
		}
		found := &Release{Version: version}
		for _, asset := range r.Assets {
			switch asset.Name {
			case archiveName(version):
				found.archive = asset.Address
			case provenance:
				found.provenance = asset.Address
			}
		}
		// The files are uploaded after the release is created.
		if found.archive != "" && found.provenance != "" {
			latest = found
		}
	}
	return latest, nil
}

// Download returns the program of a release, once its signature is checked.
func (s *Source) Download(ctx context.Context, r *Release) ([]byte, error) {
	signatures, err := s.get(ctx, r.provenance, maxList)
	if err != nil {
		return nil, err
	}
	archive, err := s.get(ctx, r.archive, maxArchive)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(archive)
	signer := signature.Signer{Issuer: signature.Publisher.Issuer, Workflow: workflow + "v" + r.Version}
	if err := s.Verify(ctx, bytes.Split(bytes.TrimSpace(signatures), []byte("\n")), "sha256:"+hex.EncodeToString(sum[:]), signer); err != nil {
		return nil, fmt.Errorf("check the signature: %w", err)
	}
	return extract(archive)
}

func extract(archive []byte) ([]byte, error) {
	var program io.Reader
	if runtime.GOOS == "windows" {
		files, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return nil, err
		}
		file, err := files.Open("leetops.exe")
		if err != nil {
			return nil, err
		}
		defer func() { _ = file.Close() }()
		program = file
	} else {
		unzipped, err := gzip.NewReader(bytes.NewReader(archive))
		if err != nil {
			return nil, err
		}
		files := tar.NewReader(unzipped)
		for {
			header, err := files.Next()
			if err != nil {
				return nil, fmt.Errorf("find the program: %w", err)
			}
			if header.Name == "leetops" && header.Typeflag == tar.TypeReg {
				break
			}
		}
		program = files
	}
	return readAll(program, maxProgram)
}

// Install replaces a program with another one, after checking that the new one
// works on this system.
func Install(ctx context.Context, path string, program []byte, version string) error {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	// It ends in .exe because Windows does not run other files.
	file, err := os.CreateTemp(filepath.Dir(path), ".leetops-*.exe")
	if errors.Is(err, os.ErrPermission) {
		return ErrPermission
	}
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	_, err = file.Write(program)
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := os.Chmod(file.Name(), 0o755); err != nil { //nolint:gosec // everyone can run a program
		return err
	}
	out, err := exec.CommandContext(ctx, file.Name(), "--version").Output() //nolint:gosec // its signature was checked
	if err != nil {
		return fmt.Errorf("try the new version: %w", err)
	}
	if !strings.Contains(string(out), version) {
		return errors.New("the new version is not the expected one")
	}
	return replace(path, file.Name())
}

func replace(path, with string) error {
	if runtime.GOOS != "windows" {
		return os.Rename(with, path)
	}
	// Windows can rename a program that is running, but not replace it. The old
	// file is deleted by the next update.
	old := path + ".old"
	_ = os.Remove(old)
	if err := os.Rename(path, old); err != nil {
		return err
	}
	if err := os.Rename(with, path); err != nil {
		return errors.Join(err, os.Rename(old, path))
	}
	return nil
}

func (s *Source) get(ctx context.Context, address string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered with status %d", resp.StatusCode)
	}
	return readAll(resp.Body, limit)
}

func readAll(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = errors.New("the file is too large")
	}
	return data, err
}
