package command

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/cactus-platform/saguaro/cli/internal/ops"
	"github.com/cactus-platform/saguaro/cli/internal/output"
	"github.com/cactus-platform/saguaro/cli/internal/selection"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

var uuid = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

var errNoProject = usageErr("no project: choose one with cactus project use, deploy first, or pass --project")

// resolve returns the id of the project with an id or a name. An id is not
// looked up: some tokens cannot list projects.
func resolve(ctx context.Context, cl *cactus.Client, ref string) (string, error) {
	if ref == "" || uuid.MatchString(ref) {
		return ref, nil
	}
	p, err := find(ctx, cl, ref)
	return p.ID, err
}

// target returns the id of the project to work on: the option, else the one of
// the directory, else the selected one. Only in the last case, the selected
// environment becomes the value of env, unless the user gave that option. env is
// nil for commands without one.
func (a *App) target(ctx context.Context, cl *cactus.Client, option string, env *pflag.Flag) (string, error) {
	id, err := a.here(ctx, cl, option)
	if err != errNoProject {
		return id, err
	}
	s, ok, err := selection.Load(a.Getenv, cl.BaseURL)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errNoProject
	}
	a.selected = s.Name
	using := s.Name
	if env != nil {
		if !env.Changed && s.Environment != "" {
			if err := env.Value.Set(s.Environment); err != nil {
				return "", err
			}
		}
		if e := env.Value.String(); e != "" {
			using += ", " + e
		}
	}
	fmt.Fprintf(a.Err, "using %s (cactus project use)\n", using)
	return s.ID, nil
}

// here is target without the selected project, for commands that must not
// change it by surprise.
func (a *App) here(ctx context.Context, cl *cactus.Client, option string) (string, error) {
	if option != "" {
		return resolve(ctx, cl, option)
	}
	if id := ops.ReadProject("."); id != "" {
		a.remembered = true
		return id, nil
	}
	return "", errNoProject
}

func (a *App) projectUseCmd() *cobra.Command {
	var env string
	var clear bool
	c := &cobra.Command{
		Use: "use [id or name]", Short: "Remember the project to work on, for this platform", Args: args(0, 1),
		Long: `Remember the project to work on, for this platform. Without arguments, show it.

Commands then use it when there is no --project and the directory has no project of
its own. The environment is that of commands with --env. These never use the
selection: deploy, env retire, settings, limit and project delete.`,
		Example: "  cactus project use shop --env staging\n  cactus project use --clear",
	}
	c.Flags().StringVar(&env, "env", "", "also remember this environment")
	c.Flags().BoolVar(&clear, "clear", false, "forget the project")
	c.RunE = a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
		envGiven := c.Flags().Changed("env")
		if clear {
			if len(pos) > 0 || envGiven {
				return usageErr("--clear goes alone")
			}
			if err := selection.Clear(a.Getenv, cl.BaseURL); err != nil {
				return err
			}
			fmt.Fprintln(a.Out, "no project is selected")
			return nil
		}
		s, ok, err := selection.Load(a.Getenv, cl.BaseURL)
		if err != nil {
			return err
		}
		if len(pos) == 0 && !envGiven {
			if a.json {
				if !ok {
					return a.printer().JSON(nil)
				}
				return a.printer().JSON(s)
			}
			if !ok {
				return errors.New("no project is selected: cactus project use <id or name>")
			}
			fmt.Fprintln(a.Out, s)
			a.noteDirectory(s)
			return nil
		}
		if len(pos) == 1 {
			p, err := a.lookUp(ctx, cl, pos[0])
			if err != nil {
				return err
			}
			s = selection.Selection{ID: p.ID, Name: p.Name}
		} else if !ok {
			return usageErr("name the project too: cactus project use <id or name> --env %s", env)
		}
		if envGiven {
			s.Environment = env
		}
		if s.Environment != "" {
			envs, err := cl.Environments(ctx, s.ID)
			if err == nil && !slices.ContainsFunc(envs, func(e cactus.Environment) bool { return e.Name == s.Environment }) {
				fmt.Fprintf(a.Err, "note: nothing is deployed to %s yet\n", s.Environment)
			}
		}
		if err := selection.Save(a.Getenv, cl.BaseURL, s); err != nil {
			return err
		}
		return a.show(s, func(output.Printer) error {
			fmt.Fprintf(a.Out, "using %s\n", s)
			a.noteDirectory(s)
			return nil
		})
	})
	return a.asJSON(c)
}

// lookUp returns a project by its id or name. A token of one project cannot list
// them, but it can read its own.
func (a *App) lookUp(ctx context.Context, cl *cactus.Client, ref string) (cactus.Project, error) {
	if uuid.MatchString(ref) {
		return cl.Status(ctx, ref)
	}
	return find(ctx, cl, ref)
}

// noteDirectory tells when the project of the directory hides the selected one.
func (a *App) noteDirectory(s selection.Selection) {
	if id := ops.ReadProject("."); id != "" && id != s.ID {
		fmt.Fprintf(a.Err, "note: in this directory, the project in %s comes first\n", ops.ProjectFile)
	}
}
