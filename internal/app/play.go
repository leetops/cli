package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/leetops/cli/internal/catalog"
	"github.com/leetops/cli/internal/docker"
	"github.com/leetops/cli/internal/engine"
	"github.com/leetops/cli/internal/signature"
	"github.com/leetops/cli/internal/store"
	"github.com/leetops/cli/internal/ui"
	"github.com/leetops/cli/scenario"
)

func (a *App) openCatalog() (*catalog.Catalog, error) {
	return catalog.Open(a.catalogAddress, filepath.Join(a.store.Dir, "cache"))
}

func (a *App) list(ctx context.Context, _ string) error {
	c, err := a.openCatalog()
	if err != nil {
		return err
	}
	index, err := c.Index(ctx)
	if err != nil {
		if errors.Is(err, catalog.ErrNotFound) {
			err = catalog.ErrUnreachable
		}
		return err
	}
	progress, err := a.store.Progress()
	if err != nil {
		return a.sessionProblem()
	}
	u, t := a.ui, a.texts.T
	if c.Offline {
		u.Line(u.Yellow(t("list.offline")))
		u.Line()
	}
	if len(index.Scenarios) == 0 {
		u.Line(t("list.empty"))
		return nil
	}

	language := a.texts.Language()
	width := utf8.RuneCountInString(t("list.scenario"))
	for _, s := range index.Scenarios {
		width = max(width, utf8.RuneCountInString(s.TitleIn(language)))
	}
	pad := func(s string) string { return s + strings.Repeat(" ", width-utf8.RuneCountInString(s)) }
	u.Line(u.Dim(fmt.Sprintf("%-4s  %s  %s", t("list.id"), pad(t("list.scenario")), t("list.level"))))
	solved, next := 0, ""
	for _, s := range index.Scenarios {
		id := s.ID
		if _, ok := progress[s.ID]; ok {
			id = u.Green(s.ID)
			solved++
		} else if next == "" {
			next = s.ID
		}
		u.Line(id, "  ", pad(ui.Clean(s.TitleIn(language))), "  ", t("level."+string(s.Difficulty)))
	}
	u.Line()
	u.Line(u.Dim(t("list.solved", "solved", solved, "total", len(index.Scenarios))))
	if next != "" {
		u.Line(u.Dim(t("list.read")), " leetops brief ", next)
		u.Line(u.Dim(t("list.open")), " leetops start ", next)
	}
	return nil
}

// isFolder tells a folder from a scenario number.
func isFolder(arg string) bool {
	return arg == "." || arg == ".." || strings.ContainsAny(arg, `/\`)
}

// number accepts 1 for 0001.
func number(arg string) string {
	if len(arg) < 4 && strings.Trim(arg, "0123456789") == "" {
		return strings.Repeat("0", 4-len(arg)) + arg
	}
	return arg
}

func (a *App) published(ctx context.Context, arg string) (*scenario.Published, error) {
	c, err := a.openCatalog()
	if err != nil {
		return nil, err
	}
	p, err := c.Scenario(ctx, number(arg))
	if errors.Is(err, catalog.ErrNotFound) {
		return nil, problem("error.not_found", "id", arg, "command", "leetops list")
	}
	return p, err
}

func (a *App) start(ctx context.Context, arg string) error {
	u, t := a.ui, a.texts.T
	if err := docker.Ping(ctx); err != nil {
		return err
	}
	var p *scenario.Published
	var folder *scenario.Folder
	var err error
	if isFolder(arg) {
		if folder, err = a.loadFolder(arg); err != nil {
			return err
		}
		p = scenario.Publish(folder, "", scenario.LocalImage(folder.Slug))
	} else if p, err = a.published(ctx, arg); err != nil {
		return err
	}
	if ok, err := a.discardOpen(ctx); !ok {
		return err
	}

	if err := a.prepareImage(ctx, p, folder); err != nil {
		return err
	}
	starting := "start.starting"
	if p.ClusterImage != "" {
		starting = "start.cluster"
	}
	done := u.Step(t(starting))
	env, err := engine.Start(ctx, docker.Container{
		Image: p.Image, Name: "leetops-" + p.Slug, Hostname: p.Slug, Ports: p.Ports, Role: docker.Play,
	}, p.ClusterImage)
	if err != nil {
		done("")
		if errors.Is(err, engine.ErrStopped) {
			return problem("error.stopped_early")
		}
		return err
	}
	session := &store.Session{Scenario: *p, Container: env.Container, Cluster: env.Cluster, StartedAt: time.Now()}
	if err := a.store.SaveSession(session); err != nil {
		done("")
		_ = env.Remove(context.WithoutCancel(ctx))
		return err
	}
	done(t("start.started"))

	u.Line()
	a.printBrief(session, env)
	if !u.Interactive {
		u.Line()
		u.Line(u.Dim(t("start.no_terminal", "command", "leetops shell")))
		return nil
	}
	return a.enter(ctx, env)
}

// title is the number and the title, or only the title of a local folder.
func (a *App) title(s *store.Session) string {
	return ui.Clean(strings.TrimSpace(s.Scenario.ID + " " + s.Scenario.In(a.texts.Language()).Title))
}

// discardOpen makes room for a new scenario. It returns false when the player
// keeps the open one.
func (a *App) discardOpen(ctx context.Context) (bool, error) {
	session, err := a.store.Session()
	if err != nil {
		return false, a.sessionProblem()
	}
	if session != nil {
		running, err := docker.Running(ctx, session.Container)
		if err != nil {
			return false, err
		}
		if running && !a.yes {
			if !a.ui.Interactive {
				return false, problem("error.need_yes", "scenario", a.title(session))
			}
			t := a.texts.T
			if !a.ui.Confirm(t("start.discard", "scenario", a.title(session)), t("confirm.options"), t("confirm.yes")) {
				a.ui.Line(t("start.kept", "command", "leetops shell"))
				return false, nil
			}
		}
	}
	return true, a.cleanUp(ctx, session)
}

// cleanUp removes every container opened to play and the image of the session.
func (a *App) cleanUp(ctx context.Context, session *store.Session) error {
	containers, err := docker.Containers(ctx, docker.Play)
	if err != nil {
		return err
	}
	for _, id := range containers {
		if err := docker.Remove(ctx, id); err != nil {
			return err
		}
	}
	// An image that a local catalog uses cannot be downloaded again.
	if session != nil && (session.Scenario.ID == "" || !scenario.IsLocalImage(session.Scenario.Image)) {
		if err := docker.RemoveImage(ctx, session.Scenario.Image); err != nil {
			return err
		}
	}
	return a.store.ClearSession()
}

func (a *App) prepareImage(ctx context.Context, p *scenario.Published, folder *scenario.Folder) error {
	u, t := a.ui, a.texts.T
	if folder != nil {
		u.Line(u.Yellow(t("start.untrusted")))
		done := u.Step(t("start.building"))
		if err := docker.Build(ctx, p.Image, folder.Build); err != nil {
			done("")
			return err
		}
		if err := prepareCluster(ctx, p.ClusterImage); err != nil {
			done("")
			return err
		}
		done(t("start.image_ready"))
		return nil
	}

	if scenario.IsLocalImage(p.Image) {
		found, err := docker.HasImage(ctx, p.Image)
		if err != nil {
			return err
		}
		if !found {
			return problem("error.image_missing", "image", p.Image)
		}
		if err := prepareCluster(ctx, p.ClusterImage); err != nil {
			return err
		}
		u.Pass(t("start.image_ready"))
		return nil
	}

	images := []string{p.Image}
	if p.ClusterImage != "" {
		images = append(images, p.ClusterImage)
	}
	for _, image := range images {
		if err := a.download(ctx, image); err != nil {
			return err
		}
	}
	u.Pass(t("start.image_ready"))
	return nil
}

// prepareCluster finds the cluster for a local folder, like Docker does with
// its base image.
func prepareCluster(ctx context.Context, image string) error {
	if image == "" {
		return nil
	}
	if found, err := docker.HasImage(ctx, image); found || err != nil {
		return err
	}
	return docker.Pull(ctx, image)
}

// download gets a published image, only if its signature is good.
func (a *App) download(ctx context.Context, image string) error {
	u, t := a.ui, a.texts.T
	done := u.Step(t("start.verifying"))
	if err := a.verify(ctx, image, filepath.Join(a.store.Dir, "sigstore")); err != nil {
		done("")
		if errors.Is(err, context.Canceled) {
			return err
		}
		if errors.Is(err, signature.ErrNotPublic) {
			return problem("error.not_public")
		}
		if _, ok := errors.AsType[net.Error](err); ok {
			return docker.ErrNetwork
		}
		return problem("error.unsigned", "detail", err)
	}
	done("")
	found, err := docker.HasImage(ctx, image)
	if found || err != nil {
		return err
	}
	done = u.Step(t("start.downloading"))
	defer done("")
	return docker.Pull(ctx, image)
}

func (a *App) sessionProblem() error {
	return problem("error.session", "folder", a.store.Dir, "command", "leetops stop")
}

// open returns the open scenario and its environment.
func (a *App) open(ctx context.Context) (*store.Session, *engine.Environment, error) {
	session, err := a.store.Session()
	if err != nil {
		return nil, nil, a.sessionProblem()
	}
	if session == nil {
		return nil, nil, problem("error.none_open", "command", "leetops start <id>")
	}
	env, err := engine.Attach(ctx, session.Container, session.Cluster, session.Scenario.Ports)
	if errors.Is(err, engine.ErrStopped) {
		return nil, nil, a.gone(session)
	}
	return session, env, err
}

func (a *App) gone(session *store.Session) error {
	arg := session.Scenario.ID
	if arg == "" {
		arg = "<folder>"
	}
	return problem("error.gone", "command", "leetops start "+arg)
}

func (a *App) openShell(ctx context.Context, _ string) error {
	_, env, err := a.open(ctx)
	if err != nil {
		return err
	}
	return a.enter(ctx, env)
}

func (a *App) check(ctx context.Context, _ string) error {
	u, t := a.ui, a.texts.T
	session, env, err := a.open(ctx)
	if err != nil {
		return err
	}
	results, err := env.Check(ctx, session.Scenario.In(a.texts.Language()).Checks)
	if errors.Is(err, engine.ErrStopped) {
		return a.gone(session)
	}
	if err != nil {
		return err
	}
	a.printResults(results)
	u.Line()
	if !engine.Solved(results) {
		u.Status(false, t("check.broken"), a.duration(time.Since(session.StartedAt)))
		u.Line()
		u.Line(u.Dim(t("check.stuck")), " leetops hint")
		return errReported
	}

	if session.FixedAt.IsZero() {
		session.FixedAt = time.Now()
		if err := a.store.SaveSession(session); err != nil {
			return err
		}
	}
	if !session.Solved {
		if err := a.askRootCause(session); err != nil {
			return err
		}
	}
	spent := a.duration(session.FixedAt.Sub(session.StartedAt))
	u.Status(true, t("check.solved"), spent+", "+a.texts.Count("count.hints", session.Hints))
	u.Line()
	u.Line(u.Dim(t("check.postmortem")), " ", strings.TrimSpace("leetops postmortem "+session.Scenario.ID))
	stop := " leetops stop"
	if a.fromLab {
		stop = " exit, leetops stop"
	}
	u.Line(u.Dim(t("check.clean")), stop)
	return nil
}

// askRootCause marks the session as solved when the answer is right.
func (a *App) askRootCause(session *store.Session) error {
	u, t := a.ui, a.texts.T
	question := session.Scenario.In(a.texts.Language()).RootCause
	ids := slices.Sorted(maps.Keys(question.Options))
	options := make([]string, len(ids))
	for i, id := range ids {
		options[i] = ui.Clean(question.Options[id])
	}
	choice, err := u.Select(t("check.question"), t("check.move"), t("check.number"), options)
	if err != nil {
		return err
	}
	if choice < 0 {
		u.Status(false, t("check.pending", "command", "leetops check"), "")
		return errReported
	}
	// The answer is compared by identifier, since texts can be translated.
	if ids[choice] != question.Answer {
		u.Status(false, t("check.wrong"), "")
		u.Line()
		u.Line(t("check.wrong_help", "command", "leetops check"))
		return errReported
	}
	session.Solved = true
	if err := a.store.SaveSession(session); err != nil {
		return err
	}
	if session.Scenario.ID == "" {
		return nil
	}
	return a.store.AddRecord(session.Scenario.ID, store.Record{
		SolvedAt: session.FixedAt,
		Seconds:  int(session.FixedAt.Sub(session.StartedAt).Seconds()),
		Hints:    session.Hints,
	})
}

func (a *App) printResults(results []engine.Result) {
	for _, r := range results {
		if r.Passed {
			a.ui.Pass(ui.Clean(r.Name))
			continue
		}
		a.ui.Fail(ui.Clean(r.Name))
		if r.Reason != nil {
			a.ui.Line("  ", a.ui.Dim(a.texts.T(r.Reason.Key, r.Reason.Args...)))
		}
	}
}

func (a *App) duration(d time.Duration) string {
	seconds := int(d.Seconds())
	if seconds >= 3600 {
		return a.texts.T("duration.hours", "hours", seconds/3600, "minutes", seconds%3600/60)
	}
	return a.texts.T("duration.minutes", "minutes", seconds/60, "seconds", seconds%60)
}

// hint repeats the hints already shown and offers the next one.
func (a *App) hint(_ context.Context, _ string) error {
	u, t := a.ui, a.texts.T
	session, err := a.store.Session()
	if err != nil {
		return a.sessionProblem()
	}
	if session == nil {
		return problem("error.none_open", "command", "leetops start <id>")
	}
	hints := session.Scenario.In(a.texts.Language()).Hints
	show := func(i int) {
		u.Line(u.Yellow(t("hint.title", "number", i+1, "total", len(hints))))
		u.Markdown(hints[i])
		u.Line()
	}
	for i := range min(session.Hints, len(hints)) {
		show(i)
	}
	for first := session.Hints == 0; session.Hints < len(hints); first = false {
		if !first && !u.Confirm(t("hint.next"), t("confirm.options"), t("confirm.yes")) {
			return nil
		}
		if !first {
			u.Line()
		}
		// Hints that are asked for after the fix do not count.
		if session.FixedAt.IsZero() {
			session.Hints++
			if err := a.store.SaveSession(session); err != nil {
				return err
			}
			show(session.Hints - 1)
			continue
		}
		for i := session.Hints; i < len(hints); i++ {
			show(i)
		}
		return nil
	}
	u.Line(u.Dim(t("hint.last")))
	return nil
}

func (a *App) stop(ctx context.Context, _ string) error {
	session, readErr := a.store.Session()
	containers, err := docker.Containers(ctx, docker.Play)
	if err != nil {
		return err
	}
	if session == nil && readErr == nil && len(containers) == 0 {
		a.ui.Line(a.texts.T("stop.none"))
		return nil
	}
	if err := a.cleanUp(ctx, session); err != nil {
		return err
	}
	name := "LeetOps"
	if session != nil {
		name = a.title(session)
	}
	if session != nil && session.Scenario.ClusterImage != "" {
		a.ui.Pass(a.texts.T("stop.cluster", "scenario", name, "command", "docker image rm "+session.Scenario.ClusterImage))
		return nil
	}
	a.ui.Pass(a.texts.T("stop.done", "scenario", name))
	return nil
}

func (a *App) postmortem(ctx context.Context, arg string) error {
	session, err := a.store.Session()
	if err != nil {
		return a.sessionProblem()
	}
	if session != nil && (arg == "" || number(arg) == session.Scenario.ID) {
		progress, err := a.store.Progress()
		if err != nil {
			return a.sessionProblem()
		}
		if _, before := progress[session.Scenario.ID]; !session.Solved && !before {
			return problem("postmortem.locked", "scenario", a.title(session))
		}
		a.showPostmortem(&session.Scenario)
		return nil
	}
	if arg == "" {
		return problem("help.usage", "usage", "leetops postmortem <id>")
	}
	progress, err := a.store.Progress()
	if err != nil {
		return a.sessionProblem()
	}
	p, err := a.published(ctx, arg)
	// Without a connection it is unknown whether the scenario exists, but it is
	// certain that this player has not solved it.
	if _, ok := progress[number(arg)]; !ok && (err == nil || errors.Is(err, catalog.ErrUnreachable)) {
		return problem("postmortem.locked", "scenario", number(arg))
	}
	if err != nil {
		return err
	}
	a.showPostmortem(p)
	return nil
}

func (a *App) showPostmortem(p *scenario.Published) {
	p = p.In(a.texts.Language())
	a.ui.Line(a.ui.Bold(ui.Clean(strings.TrimSpace(p.ID + " " + p.Title))))
	a.ui.Line()
	a.ui.Markdown(p.Postmortem)
}

// workingDir shortens a path for the player when it is inside the current one.
func workingDir(path string) string {
	if wd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(wd, path); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	return path
}
