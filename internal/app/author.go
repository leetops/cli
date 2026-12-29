package app

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/leetops/cli/internal/docker"
	"github.com/leetops/cli/internal/engine"
	"github.com/leetops/cli/scenario"
)

const (
	testRounds = 2

	// settle is how long a service may take to come up after the solution.
	settle = 20 * time.Second
	// settleCluster is longer, because Kubernetes replaces the pods first.
	settleCluster = time.Minute
	// boot is how long a scenario may take to look broken for good.
	boot = 2 * time.Second
)

//go:embed template
var template embed.FS

func (a *App) loadFolder(dir string) (*scenario.Folder, error) {
	folder, err := scenario.Load(dir)
	if err != nil {
		return nil, problem("error.folder", "folder", dir, "detail", err)
	}
	return folder, nil
}

// newScenario creates a folder with a small scenario that already works.
func (a *App) newScenario(_ context.Context, arg string) error {
	dir, err := filepath.Abs(arg)
	if err != nil {
		return err
	}
	if err := scenario.CheckSlug(filepath.Base(dir)); err != nil {
		return problem("error.other", "detail", err)
	}
	if err := os.Mkdir(dir, 0o755); errors.Is(err, fs.ErrExist) { //nolint:gosec // a folder to share
		return problem("error.exists", "folder", workingDir(dir))
	} else if err != nil {
		return err
	}
	entries, err := template.ReadDir("template")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		data, err := template.ReadFile("template/" + entry.Name())
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if strings.HasSuffix(entry.Name(), ".sh") {
			mode = 0o755
		}
		if err := os.WriteFile(filepath.Join(dir, entry.Name()), data, mode); err != nil {
			return err
		}
	}
	a.ui.Pass(a.texts.T("new.done", "folder", workingDir(dir)))
	a.ui.Line(a.texts.T("new.next", "command", "leetops test "+workingDir(dir)))
	return nil
}

// test checks the contract of a scenario: broken when it starts, solved after
// solution.sh, the same way every time.
func (a *App) test(ctx context.Context, dir string) error {
	u, t := a.ui, a.texts.T
	folder, err := a.loadFolder(dir)
	if err != nil {
		return err
	}
	u.Pass(t("test.format"))
	if err := docker.Ping(ctx); err != nil {
		return err
	}

	u.Line(u.Yellow(t("start.untrusted")))
	image := "leetops-test/" + folder.Slug + ":latest"
	done := u.Step(t("start.building"))
	defer func() { _ = docker.RemoveImage(context.WithoutCancel(ctx), image) }()
	if err := docker.Build(ctx, image, folder.Build); err != nil {
		done("")
		return err
	}
	if err := prepareCluster(ctx, clusterImage(folder)); err != nil {
		done("")
		return err
	}
	done(t("start.image_ready"))
	for round := range testRounds {
		u.Line()
		u.Line(u.Bold(t("test.round", "round", round+1, "total", testRounds)))
		if err := a.testRound(ctx, folder, image); err != nil {
			if errors.Is(err, engine.ErrStopped) {
				return problem("test.stopped")
			}
			return err
		}
	}
	u.Line()
	u.Status(true, t("test.passed"), "")
	return nil
}

func clusterImage(folder *scenario.Folder) string {
	return scenario.Publish(folder, "", "").ClusterImage
}

func (a *App) testRound(ctx context.Context, folder *scenario.Folder, image string) error {
	u, t := a.ui, a.texts.T
	env, err := engine.Start(ctx, docker.Container{
		Image:    image,
		Name:     fmt.Sprintf("leetops-test-%s-%d", folder.Slug, os.Getpid()),
		Hostname: folder.Slug,
		Ports:    folder.Manifest.Ports,
		Role:     docker.Test,
	}, clusterImage(folder))
	if err != nil {
		return err
	}
	defer func() { _ = env.Remove(context.WithoutCancel(ctx)) }()

	// A healthy service may need a moment, so an early failure proves nothing.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(boot):
	}
	results, err := env.Check(ctx, folder.Manifest.Checks)
	if err != nil {
		return err
	}
	if engine.Solved(results) {
		return problem("test.not_broken")
	}
	u.Pass(t("test.broken"))

	status, err := env.Solve(ctx, folder.Solution)
	if err != nil {
		return err
	}
	if status != 0 {
		return problem("test.solution_failed", "status", status)
	}
	limit := settle
	if env.Cluster != "" {
		limit = settleCluster
	}
	results, err = env.WaitSolved(ctx, folder.Manifest.Checks, limit)
	if err != nil {
		return err
	}
	if !engine.Solved(results) {
		u.Fail(t("test.not_solved"))
		a.printResults(results)
		return errReported
	}
	u.Pass(t("test.solved"))
	return nil
}
