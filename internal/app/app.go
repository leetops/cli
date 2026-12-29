// Package app implements the commands of the CLI.
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/leetops/cli/internal/catalog"
	"github.com/leetops/cli/internal/docker"
	"github.com/leetops/cli/internal/engine"
	"github.com/leetops/cli/internal/i18n"
	"github.com/leetops/cli/internal/signature"
	"github.com/leetops/cli/internal/store"
	"github.com/leetops/cli/internal/ui"
	"github.com/leetops/cli/internal/update"
	"github.com/leetops/cli/manifest"
)

// Version is set when a release is built.
var Version = "0.1.0-dev"

// errReported ends the program with status 1 after the reason was printed.
var errReported = errors.New("reported")

// messageError is a problem with its own text.
type messageError struct {
	key  string
	args []any
}

func (e *messageError) Error() string { return e.key }

func problem(key string, args ...any) error { return &messageError{key, args} }

// App holds what every command needs.
type App struct {
	ui    *ui.UI
	texts *i18n.Texts
	store *store.Store

	catalogAddress string
	yes            bool
	fromLab        bool // the command comes from the shell of the scenario

	// verify checks the signature of a published image before it is downloaded.
	verify func(ctx context.Context, image, cacheDir string) error
	// shell opens a shell in a container. Tests replace it.
	shell func(id, tools string) error
	// releases are the published versions of the CLI.
	releases *update.Source
}

type command struct {
	name  string
	usage string
	help  string
	args  int // -1 when the argument is optional
	run   func(a *App, ctx context.Context, arg string) error
}

// groups follow the order of the welcome screen.
var groups = []struct {
	title    string
	commands []command
}{
	{"help.start", []command{
		{"list", "list", "help.list", 0, (*App).list},
		{"start", "start <id>", "help.open", 1, (*App).start},
		{"update", "update", "help.update", 0, (*App).update},
	}},
	{"help.during", []command{
		{"brief", "brief [id]", "help.brief", -1, (*App).brief},
		{"check", "check", "help.check", 0, (*App).check},
		{"hint", "hint", "help.hint", 0, (*App).hint},
		{"shell", "shell", "help.shell", 0, (*App).openShell},
		{"stop", "stop", "help.stop", 0, (*App).stop},
		{"postmortem", "postmortem [id]", "help.postmortem", -1, (*App).postmortem},
	}},
	{"help.authors", []command{
		{"new", "new <slug>", "help.new", 1, (*App).newScenario},
		{"test", "test <folder>", "help.test", 1, (*App).test},
	}},
}

// Run executes the CLI and returns its exit status.
func Run(ctx context.Context, args []string) int {
	return newApp().run(ctx, args)
}

func newApp() *App {
	return &App{ui: ui.New(), verify: signature.Verify, shell: docker.Shell, releases: update.GitHub()}
}

func (a *App) run(ctx context.Context, args []string) int {
	a.ui.Cancel = ctx.Done()
	language := os.Getenv("LEETOPS_LANG")
	a.catalogAddress = os.Getenv("LEETOPS_CATALOG")
	if a.catalogAddress == "" {
		a.catalogAddress = catalog.Default
	}
	flags := flag.NewFlagSet("leetops", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&language, "lang", language, "")
	flags.StringVar(&a.catalogAddress, "catalog", a.catalogAddress, "")
	flags.BoolVar(&a.yes, "yes", false, "")
	version := flags.Bool("version", false, "")
	words, flagErr := parse(flags, args)

	var err error
	if a.texts, err = i18n.Load(language); err == nil {
		a.store, err = store.Open()
	}
	if err != nil {
		_, _ = fmt.Fprintln(a.ui.Out, err)
		return 1
	}

	switch {
	case errors.Is(flagErr, flag.ErrHelp) || len(words) > 0 && words[0] == "help":
		a.welcome()
		return 0
	case flagErr != nil:
		err = problem("error.other", "detail", flagErr)
	case *version || len(words) > 0 && words[0] == "version":
		a.ui.Line("leetops ", Version)
		return 0
	case len(words) == 0:
		tell := a.notice(ctx)
		a.welcome()
		tell()
		return 0
	case words[0] == "list":
		tell := a.notice(ctx)
		if err = a.dispatch(ctx, words); err == nil {
			tell()
		}
	default:
		err = a.dispatch(ctx, words)
	}
	return a.report(err)
}

// report explains an error and returns the exit status.
func (a *App) report(err error) int {
	if err == nil {
		return 0
	}
	if !errors.Is(err, errReported) {
		a.ui.Fail(ui.Clean(a.explain(err)))
	}
	return 1
}

// parse accepts options before and after the command.
func parse(flags *flag.FlagSet, args []string) ([]string, error) {
	var words []string
	for {
		if err := flags.Parse(args); err != nil {
			return words, err
		}
		if flags.NArg() == 0 {
			return words, nil
		}
		words = append(words, flags.Arg(0))
		args = flags.Args()[1:]
	}
}

func (a *App) dispatch(ctx context.Context, words []string) error {
	name, args := words[0], words[1:]
	for _, group := range groups {
		i := slices.IndexFunc(group.commands, func(c command) bool { return c.name == name })
		if i < 0 {
			continue
		}
		c := group.commands[i]
		if len(args) > 1 || c.args == 1 && len(args) == 0 || c.args == 0 && len(args) > 0 {
			return problem("help.usage", "usage", "leetops "+c.usage)
		}
		return c.run(a, ctx, strings.Join(args, ""))
	}
	return problem("error.unknown_command", "command", name, "help", "leetops")
}

// explain turns an error into a text that says what to do.
func (a *App) explain(err error) string {
	t := a.texts.T
	if m, ok := errors.AsType[*messageError](err); ok {
		return t(m.key, m.args...)
	}
	for _, known := range []struct {
		err  error
		key  string
		args []any
	}{
		{context.Canceled, "error.cancelled", nil},
		{ui.ErrCancelled, "error.cancelled", nil},
		{docker.ErrMissing, "error.no_docker", nil},
		{docker.ErrStopped, "error.docker_stopped", []any{"command", "sudo systemctl start docker"}},
		{docker.ErrPermission, "error.docker_permission", []any{"command", "sudo usermod -aG docker $USER"}},
		{docker.ErrSpace, "error.no_space", []any{"command", "docker system prune"}},
		{docker.ErrNetwork, "error.no_internet", nil},
		{docker.ErrPort, "error.port_in_use", nil},
		{catalog.ErrAddress, "error.catalog_address", []any{"address", a.catalogAddress}},
		{catalog.ErrUnavailable, "error.catalog_unavailable", []any{"address", a.catalogAddress}},
		{catalog.ErrUnreachable, "error.catalog", []any{"address", a.catalogAddress}},
		{catalog.ErrLocalImage, "error.local_image", nil},
		{manifest.ErrNewerSchema, "error.newer_schema", nil},
		{engine.ErrCluster, "error.cluster", nil},
		{engine.ErrStopped, "error.gone", []any{"command", "leetops start"}},
	} {
		if errors.Is(err, known.err) {
			return t(known.key, known.args...)
		}
	}
	if invalid, ok := errors.AsType[*catalog.InvalidError](err); ok {
		return t("error.catalog_invalid", "address", a.catalogAddress, "detail", invalid.Err)
	}
	if other, ok := errors.AsType[*docker.Error](err); ok {
		return t("error.docker", "detail", other.Detail)
	}
	return t("error.other", "detail", err)
}

func (a *App) welcome() {
	u, t := a.ui, a.texts.T
	u.Line(u.Green(" ▄█▄▄"), " ", u.Red("▄▀▀▀▄"))
	u.Line(u.Green("▀▄█▄ "), " ", u.Red("   ▄▀"), "  ", u.Bold("leetops"), " ", u.Dim(Version))
	u.Line(u.Green("▄▄█▄▀"), " ", u.Red("  ▀  "), "  ", u.Dim(t("tagline")))
	u.Line(u.Green("  ▀  "), " ", u.Red("  ▀  "))
	row := func(name, help string) {
		u.Line("  ", u.Yellow(name), strings.Repeat(" ", max(1, 18-len(name))), t(help))
	}
	for _, group := range groups {
		u.Line()
		u.Line(u.Bold(t(group.title)))
		for _, c := range group.commands {
			row(c.usage, c.help)
		}
	}
	u.Line()
	u.Line(u.Bold(t("help.options")))
	row("--yes", "help.yes")
	row("--catalog <url>", "help.catalog")
	row("--lang <code>", "help.lang")
	row("--version", "help.version")
}
