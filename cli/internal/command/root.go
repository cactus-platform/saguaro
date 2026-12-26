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

	"github.com/cactus-platform/saguaro/cli/internal/config"
	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

const defaultAPI = "http://localhost:8080"

// App is the command line and what it needs from the outside.
type App struct {
	Out, Err io.Writer
	In       io.Reader
	Getenv   func(string) string
	Terminal bool // whether Out is one
	// ReadSecret reads a line without showing it. It is nil without a terminal.
	ReadSecret func(context.Context) (string, error)

	api, token, profile string // the global options
	json                bool

	used       connection // by the command
	remembered bool       // the project comes from the directory
}

// New returns the command line of this process.
func New() *App {
	a := &App{Out: os.Stdout, Err: os.Stderr, In: os.Stdin, Getenv: os.Getenv, Terminal: term.IsTerminal(int(os.Stdout.Fd()))}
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
	root := a.root()
	root.SetArgs(append([]string{}, args...)) // never nil: that means os.Args
	cmd, err := root.ExecuteContextC(ctx)
	if err == nil {
		return 0
	}
	fmt.Fprintf(a.Err, "%s: %v\n", cmd.CommandPath(), err)
	if errors.Is(err, errUsage) {
		fmt.Fprintf(a.Err, "see: %s --help\n", cmd.CommandPath())
		return 2
	}
	var api *cactus.APIError
	if errors.As(err, &api) {
		a.hint(api)
	}
	return 1
}

// hint says what may help against an error of the API.
func (a *App) hint(e *cactus.APIError) {
	where := a.used.api
	if a.used.profile != "" {
		where += " (profile " + a.used.profile + ")"
	}
	switch {
	case e.Status == 401 && a.used.withheld:
		fmt.Fprintf(a.Err, "the token of the profile was not sent, since it is not for %s: use --token, or cactus login --api %[1]s\n", a.used.api)
	case e.Status == 401:
		fmt.Fprintf(a.Err, "no valid token for %s: try cactus login\n", where)
	case e.Status == 404 && a.remembered:
		fmt.Fprintf(a.Err, "the project in %s may be of another platform than %s: choose with --profile or --project\n", projectFile, where)
	}
}

func (a *App) root() *cobra.Command {
	root := &cobra.Command{
		Use:   "cactus",
		Short: "Deploy projects to Cactus and watch them run",
		Long: `Deploy projects to Cactus and watch them run.

The project is remembered in a .cactus-project file after the first deploy, or
given with --project. "cactus login" remembers a platform and your token; the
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
		&cobra.Group{ID: "admin", Title: "Administration:"},
	)
	add := func(group string, cmds ...*cobra.Command) {
		for _, c := range cmds {
			c.GroupID = group
			root.AddCommand(c)
		}
	}
	add("work", a.deployCmd(), a.statusCmd(), a.listCmd(), a.projectCmd(), a.invokeCmd(), a.bindCmd(), a.envCmd())
	add("watch", a.logsCmd(), a.callsCmd(), a.statsCmd(), a.usageCmd(), a.traceCmd())
	add("you", a.loginCmd(), a.logoutCmd(), a.profileCmd(), a.meCmd())
	add("admin", a.tokenCmd(), a.userCmd(), a.groupCmd(), a.roleCmd(), a.limitCmd(), a.accessCmd(), a.settingsCmd())
	root.AddCommand(a.versionCmd())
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
	color := a.Terminal && a.Getenv("NO_COLOR") == "" && a.Getenv("TERM") != "dumb"
	if runtime.GOOS == "windows" && a.Getenv("WT_SESSION") == "" && a.Getenv("TERM") == "" {
		color = false // the old console shows the codes
	}
	return output.Printer{W: a.Out, Terminal: a.Terminal, Color: color}
}

// show prints v as JSON if asked to, else with text.
func (a *App) show(v any, text func(output.Printer) error) error {
	if a.json {
		return a.printer().JSON(v)
	}
	return text(a.printer())
}

// connection is the platform a command talks to.
type connection struct {
	api, token, profile string
	withheld            bool // the profile has a token, for another platform
}

func first(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

// connect chooses the platform and the token: the options, then the environment,
// then the profile. The token of a profile is only ever sent to its platform.
func (a *App) connect() (connection, error) {
	cfg, _, err := a.config()
	if err != nil {
		return connection{}, err
	}
	chosen := first(a.profile, a.Getenv("CACTUS_PROFILE"))
	name := first(chosen, cfg.Current)
	p, ok := cfg.Profiles[name]
	if chosen != "" && !ok {
		return connection{}, fmt.Errorf("no profile %q: see cactus profile list", chosen)
	}
	envAPI, envToken := a.Getenv("CACTUS_API"), a.Getenv("CACTUS_TOKEN")
	if a.profile != "" { // an option too, so it comes before the environment
		envAPI = ""
		if p.Token != "" {
			envToken = ""
		}
	}
	c := connection{api: first(a.api, envAPI, p.API, defaultAPI), token: first(a.token, envToken)}
	if ok && config.SameAPI(c.api, p.API) {
		c.profile = name
		c.token = first(c.token, p.Token)
	} else {
		c.withheld = c.token == "" && p.Token != ""
	}
	return c, config.CheckAPI(c.api)
}

func (a *App) client() (*cactus.Client, error) {
	c, err := a.connect()
	if err != nil {
		return nil, err
	}
	a.used = c
	return &cactus.Client{BaseURL: c.api, Token: c.token}, nil
}

func (a *App) config() (*config.Config, string, error) {
	path, err := config.Path(a.Getenv)
	if err != nil {
		return nil, "", err
	}
	cfg, err := config.Load(path)
	return cfg, path, err
}

// call makes the RunE of a command that talks to the API.
func (a *App) call(run func(ctx context.Context, cl *cactus.Client, pos []string) error) func(*cobra.Command, []string) error {
	return func(c *cobra.Command, pos []string) error {
		cl, err := a.client()
		if err != nil {
			return err
		}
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
