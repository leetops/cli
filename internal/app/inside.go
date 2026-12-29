package app

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/leetops/cli/internal/bridge"
	"github.com/leetops/cli/internal/engine"
	"github.com/leetops/cli/internal/store"
	"github.com/leetops/cli/internal/ui"
	"github.com/leetops/cli/manifest"
)

// brief shows the mission of the open scenario, or presents a published one
// that the player may want to open.
func (a *App) brief(ctx context.Context, arg string) error {
	if arg != "" {
		return a.preview(ctx, arg)
	}
	session, env, err := a.open(ctx)
	if err != nil {
		return err
	}
	a.printBrief(session, env)
	return nil
}

func (a *App) preview(ctx context.Context, arg string) error {
	p, err := a.published(ctx, arg)
	if err != nil {
		return err
	}
	u, t := a.ui, a.texts.T
	text := p.In(a.texts.Language())
	u.Line(u.Bold(p.ID + " " + ui.Clean(text.Title)))
	u.Line(u.Dim(strings.Join([]string{
		ui.Clean(p.Category), t("level." + string(p.Difficulty)), t("brief.minutes", "minutes", p.EstimatedMinutes),
	}, ", ")))
	u.Line()
	u.Markdown(text.Brief)
	u.Line()
	u.Line(u.Dim(t("brief.open")), " leetops start ", p.ID)
	return nil
}

func (a *App) printBrief(session *store.Session, env *engine.Environment) {
	u := a.ui
	u.Status(session.Solved, a.title(session), "")
	u.Line()
	u.Markdown(session.Scenario.In(a.texts.Language()).Brief)
	if len(session.Scenario.Ports) > 0 {
		u.Line()
	}
	for _, port := range session.Scenario.Ports {
		address := fmt.Sprintf("127.0.0.1:%d", env.Ports[port])
		if slices.ContainsFunc(session.Scenario.Checks, func(c manifest.Check) bool { return c.HTTP != nil && c.HTTP.Port == port }) {
			address = "http://" + address
		}
		u.Line(u.Dim(a.texts.T("start.address", "port", port, "address", address)))
	}
}

// enter opens a shell in the scenario. The leetops command also works inside,
// so that one terminal of any kind is enough.
func (a *App) enter(ctx context.Context, env *engine.Environment) error {
	u, t := a.ui, a.texts.T
	b, err := bridge.Open(ctx, env.Container, a.inside)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	u.Line()
	tools := ""
	if err == nil {
		defer b.Close()
		tools = b.Dir
		u.Line(t("start.inside"))
	} else {
		// For example, when the scenario has no space left for the command.
		u.Line(t("start.other_terminal"))
	}
	u.Line()
	for _, row := range [][2]string{
		{"leetops brief", "help.brief"},
		{"leetops check", "help.check"},
		{"leetops hint", "help.hint"},
		{"exit", "help.exit"},
	} {
		u.Line("  ", u.Yellow(fmt.Sprintf("%-15s", row[0])), t(row[1]))
	}
	u.Line()
	return a.shell(env.Container, tools)
}

// inside runs a command that comes from the shell of the scenario.
func (a *App) inside(ctx context.Context, words []string, in io.Reader, out io.Writer) int {
	inner := *a
	inner.fromLab = true
	// The arrow keys are not available here: questions are answered by number.
	// Reading from the bridge ends with its context, so Cancel is not needed.
	inner.ui = &ui.UI{In: in, Out: out, Color: a.ui.Color, Width: a.ui.Width}
	name, arg := "", ""
	if len(words) > 0 {
		name, arg = words[0], strings.Join(words[1:], "")
	}
	var err error
	switch name {
	case "brief":
		err = inner.brief(ctx, arg)
	case "check":
		err = inner.check(ctx, arg)
	case "hint":
		err = inner.hint(ctx, arg)
	case "postmortem":
		err = inner.postmortem(ctx, arg)
	default:
		err = problem("error.inside", "commands", "brief, check, hint, postmortem")
	}
	return inner.report(err)
}
