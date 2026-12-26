package command

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

const day = "2006-01-02 15:04"

func when(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.Local().Format(day)
}

// kind names what the API calls an environment.
func kind(k string) string {
	if k == "" || k == "env" {
		return "environment"
	}
	return k
}

func (a *App) environmentCmd() *cobra.Command {
	var id string
	cmd := parent(&cobra.Command{
		Use: "environment", Short: "Manage environments, tags and previews",
		Long: "Manage environments, tags and previews. To manage the variables of an environment, use cactus env.",
	})
	cmd.PersistentFlags().StringVar(&id, "project", "", "id or name of the project (default: the one of the directory, else of cactus project use)")
	in := func(run func(ctx context.Context, cl *cactus.Client, id string, pos []string) error) func(*cobra.Command, []string) error {
		return a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			id, err := a.target(ctx, cl, id, nil)
			if err != nil {
				return err
			}
			return run(ctx, cl, id, pos)
		})
	}

	list := a.asJSON(&cobra.Command{
		Use: "list", Short: "List what the project serves", Args: args(0, 0),
		RunE: in(func(ctx context.Context, cl *cactus.Client, id string, _ []string) error {
			envs, err := cl.Environments(ctx, id)
			if err != nil {
				return err
			}
			return a.show(envs, func(out output.Printer) error {
				if len(envs) == 0 {
					fmt.Fprintln(a.Err, "nothing is deployed yet")
				}
				var rows [][]any
				for _, e := range envs {
					rows = append(rows, []any{e.Name, kind(e.Kind), len(e.Functions), when(&e.UpdatedAt), when(e.ExpiresAt)})
				}
				return out.Table([]string{"NAME", "KIND", "FUNCTIONS", "UPDATED", "EXPIRES"}, rows)
			})
		}),
	})

	type detail struct {
		cactus.Environment
		Variables []string `json:"variables"` // null when they cannot be read
		Problem   string   `json:"problem,omitempty"`
	}
	show := a.asJSON(&cobra.Command{
		Use: "show <name>", Short: "Show the functions and the variable names of an environment", Args: args(1, 1),
		RunE: in(func(ctx context.Context, cl *cactus.Client, id string, pos []string) error {
			e, err := cl.Environment(ctx, id, pos[0])
			if err != nil {
				return err
			}
			d := detail{Environment: e}
			if names, err := cl.EnvNames(ctx, id, e.Name); err != nil {
				d.Problem = "variables: " + why(err)
			} else {
				d.Variables = append([]string{}, names...)
			}
			return a.show(d, func(out output.Printer) error {
				fmt.Fprintf(out.W, "%s, %s, updated %s", e.Name, kind(e.Kind), when(&e.UpdatedAt))
				if e.ExpiresAt != nil {
					fmt.Fprintf(out.W, ", expires %s", when(e.ExpiresAt))
				}
				if e.Stage > 0 {
					fmt.Fprintf(out.W, ", stage %d", e.Stage)
				}
				if d := e.Deployment; d != nil {
					fmt.Fprintf(out.W, "\nServes deployment %s", name(*d))
					if d.By != "" {
						fmt.Fprintf(out.W, " by %s", output.Clean(d.By))
					}
				}
				fmt.Fprint(out.W, "\n\nFunctions\n")
				var rows [][]any
				for _, f := range e.Functions {
					rows = append(rows, []any{"  " + f.Name, strings.Join(f.Routes, ", ")})
				}
				if len(rows) == 0 {
					fmt.Fprintln(out.W, "  none")
				}
				if err := out.List(rows); err != nil {
					return err
				}
				fmt.Fprintf(out.W, "\nVariables\n  %s\n", cmp.Or(strings.Join(d.Variables, ", "), strings.TrimPrefix(d.Problem, "variables: "), "none"))
				return nil
			})
		}),
	})

	var yes, purge bool
	retire := &cobra.Command{
		Use: "retire <name>", Short: "Stop serving an environment", Args: args(1, 1),
		RunE: in(func(ctx context.Context, cl *cactus.Client, id string, pos []string) error {
			e, err := cl.Environment(ctx, id, pos[0])
			if err != nil {
				return err
			}
			if !yes {
				what := fmt.Sprintf("This stops serving %s with its %d functions", e.Name, len(e.Functions))
				if purge {
					what += ", and deletes its secrets for good"
				}
				if err := a.confirm(ctx, what+".", e.Name); err != nil {
					return err
				}
			}
			n, err := cl.RetireEnv(ctx, id, e.Name, purge)
			if err != nil {
				return err
			}
			fmt.Fprintf(a.Out, "%s retired (%d secrets removed)\n", e.Name, n)
			return nil
		}),
	}
	retire.Flags().BoolVar(&yes, "yes", false, "do not ask for confirmation")
	retire.Flags().BoolVar(&purge, "secrets", false, "also delete the secrets of the environment")
	cmd.AddCommand(list, show, retire)
	return cmd
}

// confirm asks to type name before something that cannot be undone.
func (a *App) confirm(ctx context.Context, what, name string) error {
	a.progress.Stop()
	fmt.Fprintf(a.Err, "%s\nType its name to confirm: ", what)
	typed, _ := wait(ctx, func() (string, error) { return bufio.NewReader(a.In).ReadString('\n') }) // no input is a wrong answer
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if strings.TrimSpace(typed) != name {
		return errors.New("the name does not match: nothing was changed")
	}
	return nil
}

// why says in a few words why something could not be read.
func why(err error) string {
	var api *cactus.APIError
	if errors.As(err, &api) {
		if api.NoRoute() {
			return "the platform must be upgraded"
		}
		switch api.Status {
		case 403:
			return "not allowed"
		case 503:
			if api.Code == "history_off" {
				return "this platform keeps no history"
			}
			return "not available now"
		}
	}
	return err.Error()
}
