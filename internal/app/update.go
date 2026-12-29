package app

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/leetops/cli/internal/docker"
	"github.com/leetops/cli/internal/update"
)

const (
	noticeEvery   = 24 * time.Hour
	noticeTimeout = 2 * time.Second
)

// A program installed with "go install" knows its version from Go.
func init() {
	if info, ok := debug.ReadBuildInfo(); ok && strings.HasSuffix(Version, "-dev") && strings.HasPrefix(info.Main.Version, "v") {
		Version = strings.TrimPrefix(info.Main.Version, "v")
	}
}

func (a *App) update(ctx context.Context, _ string) error {
	u, t := a.ui, a.texts.T
	failed := func(err error) error {
		if _, ok := errors.AsType[net.Error](err); ok && ctx.Err() == nil {
			return docker.ErrNetwork
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return problem("error.update", "detail", err, "address", update.Page)
	}
	release, err := a.releases.Latest(ctx)
	if err != nil {
		return failed(err)
	}
	if release == nil || !update.Newer(release.Version, Version) {
		u.Pass(t("update.latest", "version", Version))
		return nil
	}

	done := u.Step(t("update.downloading", "version", release.Version))
	program, err := a.releases.Download(ctx, release)
	if err != nil {
		done("")
		return failed(err)
	}
	done(t("update.verified"))
	path, err := os.Executable()
	if err == nil {
		err = update.Install(ctx, path, program, release.Version)
	}
	switch {
	case errors.Is(err, update.ErrPermission) && runtime.GOOS == "windows":
		return problem("error.update_permission_windows", "folder", filepath.Dir(path))
	case errors.Is(err, update.ErrPermission):
		return problem("error.update_permission", "folder", filepath.Dir(path), "command", "sudo leetops update")
	case err != nil:
		return failed(err)
	}
	u.Pass(t("update.done", "version", release.Version))
	return nil
}

// notice looks for a new version, at most once a day, while another command
// works. The returned function tells the player about it.
func (a *App) notice(ctx context.Context) func() {
	if !a.ui.Interactive || os.Getenv("LEETOPS_NO_UPDATE_CHECK") != "" {
		return func() {}
	}
	// A problem here must never disturb the player.
	check, _ := a.store.UpdateCheck()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		if age := time.Since(check.CheckedAt); age >= 0 && age < noticeEvery {
			return
		}
		ctx, cancel := context.WithTimeout(ctx, noticeTimeout)
		defer cancel()
		if release, err := a.releases.Latest(ctx); err == nil && release != nil {
			check.Latest = release.Version
		}
		check.CheckedAt = time.Now()
		_ = a.store.SaveUpdateCheck(check)
	}()
	return func() {
		<-finished
		if update.Newer(check.Latest, Version) {
			a.ui.Line()
			a.ui.Line(a.ui.Yellow(a.texts.T("update.available", "version", check.Latest)), " leetops update")
		}
	}
}
