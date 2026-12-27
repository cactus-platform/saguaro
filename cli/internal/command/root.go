// Package command holds the commands of the cactus command line.
package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/cactus-platform/graft/cambium"
	"github.com/cactus-platform/saguaro/cli/internal/ops"
	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
	"github.com/cactus-platform/saguaro/sdk/go/profile"
)

// App is the command line and what it needs from the outside.
type App struct {
	Out, Err io.Writer
	In       io.Reader
	Getenv   func(string) string
	Terminal bool // whether Out is one
	// Width returns the width of the terminal that Err is. It is nil when Err is not one.
	Width func() int
	// ReadSecret reads a line without showing it. It is nil without a terminal.
	ReadSecret func(context.Context) (string, error)

	api, token, profile string // the global options
	json                bool

	used       profile.Connection // by the command
	remembered bool               // the project comes from the directory
	progress   *output.Progress   // nil when none is to be shown
	selected   string             // the name of the selected project, if it is used
}

// New returns the command line of this process.
func New() *App {
	a := &App{Out: os.Stdout, Err: os.Stderr, In: os.Stdin, Getenv: os.Getenv, Terminal: term.IsTerminal(int(os.Stdout.Fd()))}
	if fd := int(os.Stderr.Fd()); term.IsTerminal(fd) {
		a.Width = func() int {
			if w, _, err := term.GetSize(fd); err == nil && w > 0 {
				return w
			}
			return 80
		}
	}
	if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
		a.ReadSecret = func(ctx context.Context) (string, error) {
			before, err := term.GetState(fd)
			if err != nil {
				return "", err
			}
			defer term.Restore(fd, before) // Ctrl-C must not leave the terminal silent
			return wait(ctx, func() (string, error) {
				b, err := term.ReadPassword(fd)
				return string(b), err
			})
		}
	}
	return a
}

var errUsage = errors.New("invalid usage")

func usageErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errUsage, fmt.Sprintf(format, args...))
}

// Run runs one command and returns the exit code: 1 when it fails, 2 when it is
// not used as it should be.
func (a *App) Run(ctx context.Context, args []string) int {
	run := cambium.Chain(a.execute, cambium.Errors("cactus"))
	return cambium.Code(run(ctx, &cambium.Invocation{Args: args, In: a.In, Out: a.Out, Err: a.Err}))
}

func (a *App) execute(ctx context.Context, inv *cambium.Invocation) error {
	root := a.root()
	root.SetArgs(append([]string{}, inv.Args...)) // never nil: that means os.Args
	cmd, err := root.ExecuteContextC(ctx)
	if err == nil {
		return nil
	}
	e := &cambium.Error{Command: cmd.CommandPath(), Code: 1, Err: err}
	var api *cactus.APIError
	switch {
	case errors.Is(err, errUsage):
		e.Code, e.Hint = 2, "see: "+cmd.CommandPath()+" --help"
	case errors.As(err, &api):
		e.Hint = a.hint(api)
	}
	return e
}

// hint says what may help against an error of the API.
func (a *App) hint(e *cactus.APIError) string {
	where := a.used.API
	if a.used.Profile != "" {
		where += " (profile " + a.used.Profile + ")"
	}
	switch {
	case e.NoRoute():
		return fmt.Sprintf("%s does not know this: the platform must be upgraded", where)
	case e.Status == 401 && a.used.Withheld:
		return fmt.Sprintf("the token of the profile was not sent, since it is not for %s: use --token, or cactus login --api %[1]s", a.used.API)
	case e.Status == 401:
		return fmt.Sprintf("no valid token for %s: try cactus login", where)
	case e.Status == 404 && a.remembered:
		return fmt.Sprintf("the project in %s may be of another platform than %s: choose with --profile or --project", ops.ProjectFile, where)
	case e.Status == 404 && a.selected != "":
		return fmt.Sprintf("the selected project %s may no longer exist on %s: choose with cactus project use, or --project", a.selected, where)
	}
	return ""
}

func (a *App) root() *cobra.Command {
	root := &cobra.Command{
		Use:   "cactus",
		Short: "Deploy projects to Cactus and watch them run",
		Long: `Deploy projects to Cactus and watch them run.

The project is the one given with --project, else the one that the first deploy
remembered in a .cactus-project file, else the one of "cactus project use". "cactus login" remembers a platform and your token; the
options --api and --token, then $CACTUS_API and $CACTUS_TOKEN, come before it.`,
		Example: `  cactus login --api https://api.example.com
  cactus deploy
  cactus invoke prod hello
  cactus logs -f`,
		SilenceErrors: true,
		SilenceUsage:  true,
		Version:       version().String(),
	}
	root.SetVersionTemplate("{{.Version}}\n")
	root.SetOut(a.Out)
	root.SetErr(a.Err)
	root.SetIn(a.In)
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageErr("%v", err) })
	fs := root.PersistentFlags()
	fs.StringVar(&a.api, "api", "", "URL of the API")
	fs.StringVar(&a.token, "token", "", "API token")
	fs.StringVar(&a.profile, "profile", "", "the platform to use, from cactus login")

	root.AddGroup(
		&cobra.Group{ID: "work", Title: "Projects:"},
		&cobra.Group{ID: "watch", Title: "Watching:"},
		&cobra.Group{ID: "you", Title: "You and your platforms:"},
		&cobra.Group{ID: "versions", Title: "Versions of cactus:"},
		&cobra.Group{ID: "admin", Title: "Administration:"},
	)
	add := func(group string, cmds ...*cobra.Command) {
		for _, c := range cmds {
			c.GroupID = group
			root.AddCommand(c)
		}
	}
	add("work", a.uiCmd(), a.overviewCmd(), a.deployCmd(), a.statusCmd(), a.listCmd(), a.projectCmd(), a.environmentCmd(), a.domainCmd(), a.functionCmd(), a.invokeCmd(), a.envCmd(),
		a.deploymentsCmd(), a.promoteCmd(), a.rollbackCmd(), a.bindCmd(), a.unbindCmd())
	add("watch", a.logsCmd(), a.callsCmd(), a.runsCmd(), a.statsCmd(), a.usageCmd(), a.traceCmd())
	add("you", a.loginCmd(), a.logoutCmd(), a.profileCmd(), a.meCmd())
	add("admin", a.tokenCmd(), a.userCmd(), a.groupCmd(), a.roleCmd(), a.limitCmd(), a.accessCmd(), a.settingsCmd(), a.stackCmd())
	add("versions", a.versionCmd())
	add("versions", a.graftCmds()...)
	a.addCompletion(root)
	return parent(root)
}

// parent makes a command that only has subcommands refuse anything else.
func parent(cmd *cobra.Command, subs ...*cobra.Command) *cobra.Command {
	cmd.AddCommand(subs...)
	cmd.DisableFlagsInUseLine = true
	cmd.Args = cobra.ArbitraryArgs
	cmd.RunE = func(c *cobra.Command, args []string) error {
		if len(args) == 0 {
			fmt.Fprint(c.ErrOrStderr(), c.UsageString())
			return usageErr("a command is missing")
		}
		return unknown(c, args[0])
	}
	return cmd
}

func unknown(c *cobra.Command, name string) error {
	if c.SuggestionsMinimumDistance == 0 {
		c.SuggestionsMinimumDistance = 2
	}
	if s := c.SuggestionsFor(name); len(s) > 0 {
		return usageErr("unknown command %q, did you mean %s?", name, strings.Join(s, " or "))
	}
	return usageErr("unknown command %q", name)
}

// args checks the number of arguments. A negative most has no maximum.
func args(least, most int) cobra.PositionalArgs {
	return func(c *cobra.Command, pos []string) error {
		if len(pos) < least || most >= 0 && len(pos) > most {
			return usageErr("usage: %s", strings.TrimSuffix(c.UseLine(), " [flags]"))
		}
		return nil
	}
}

// asJSON adds --json to a command that reads.
func (a *App) asJSON(c *cobra.Command) *cobra.Command {
	c.Flags().BoolVar(&a.json, "json", false, "print JSON")
	return c
}

func (a *App) printer() output.Printer {
	return output.Printer{W: a.Out, Terminal: a.Terminal, Color: a.Terminal && a.Getenv("NO_COLOR") == "" && a.codes()}
}

// codes reports whether the terminal understands escape codes.
func (a *App) codes() bool {
	if runtime.GOOS == "windows" && a.Getenv("WT_SESSION") == "" && a.Getenv("TERM") == "" {
		return false // the old console shows them
	}
	return a.Getenv("TERM") != "dumb"
}

// showProgress prepares the line that shows what is going on, for a terminal.
func (a *App) showProgress() {
	if a.progress == nil && a.Width != nil && !a.json && a.codes() {
		a.progress = output.NewProgress(a.Err, a.Getenv("NO_COLOR") == "", a.Width)
		a.Out, a.Err = a.progress.Over(a.Out, a.Terminal), a.progress.Over(a.Err, false)
	}
}

// show prints v as JSON if asked to, else with text.
func (a *App) show(v any, text func(output.Printer) error) error {
	if a.json {
		return a.printer().JSON(v)
	}
	return text(a.printer())
}

func first(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

func (a *App) client() (*cactus.Client, error) {
	cfg, _, err := a.config()
	if err != nil {
		return nil, err
	}
	c, err := cfg.Choose(profile.Options{API: a.api, Token: a.token, Profile: a.profile}, a.Getenv)
	if err != nil {
		return nil, err
	}
	a.used = c
	return &cactus.Client{BaseURL: c.API, Token: c.Token}, nil
}

func (a *App) config() (*profile.Config, string, error) {
	path, err := profile.Path(a.Getenv)
	if err != nil {
		return nil, "", err
	}
	cfg, err := profile.Load(path)
	return cfg, path, err
}

// call makes the RunE of a command that talks to the API.
func (a *App) call(run func(ctx context.Context, cl *cactus.Client, pos []string) error) func(*cobra.Command, []string) error {
	return func(c *cobra.Command, pos []string) error {
		cl, err := a.client()
		if err != nil {
			return err
		}
		a.showProgress()
		a.progress.Start("asking " + cl.BaseURL)
		defer a.progress.Stop()
		return run(c.Context(), cl, pos)
	}
}

// wait runs read, which cannot be interrupted, until ctx ends.
func wait(ctx context.Context, read func() (string, error)) (string, error) {
	type answer struct {
		s   string
		err error
	}
	done := make(chan answer, 1)
	go func() {
		s, err := read()
		done <- answer{s, err}
	}()
	select {
	case r := <-done:
		return r.s, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
