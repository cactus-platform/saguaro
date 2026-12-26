package command

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

func (a *App) envCmd() *cobra.Command {
	var id, env string
	cmd := parent(&cobra.Command{Use: "env", Short: "Manage the variables and secrets of an environment"})
	cmd.PersistentFlags().StringVar(&id, "project", "", "id or name of the project (default: the one of the directory, else of cactus project use)")
	cmd.PersistentFlags().StringVar(&env, "env", "prod", "environment")
	in := func(run func(ctx context.Context, cl *cactus.Client, id string, pos []string) error) func(*cobra.Command, []string) error {
		return a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			id, err := a.target(ctx, cl, id, cmd.PersistentFlags().Lookup("env"))
			if err != nil {
				return err
			}
			return run(ctx, cl, id, pos)
		})
	}

	list := a.asJSON(&cobra.Command{
		Use: "list", Short: "List the names of the variables; values are never shown", Args: args(0, 0),
		RunE: in(func(ctx context.Context, cl *cactus.Client, id string, _ []string) error {
			names, err := cl.EnvNames(ctx, id, env)
			if err != nil {
				return err
			}
			return a.show(names, func(out output.Printer) error {
				for _, n := range names {
					fmt.Fprintln(out.W, n)
				}
				return nil
			})
		}),
	})
	set := &cobra.Command{
		Use: "set NAME[=value|=@file]", Short: "Set a variable; without a value, it is read from stdin", Args: args(1, 1),
		Example: "  cactus env set GREETING=hello\n  cactus env set --env staging TLS_KEY=@key.pem\n  pass show db | cactus env set DB_PASSWORD",
		RunE: in(func(ctx context.Context, cl *cactus.Client, id string, pos []string) error {
			name, raw, hasValue := strings.Cut(pos[0], "=")
			value := []byte(raw)
			var err error
			switch {
			case !hasValue:
				value, err = a.secretValue(ctx, name)
			case strings.HasPrefix(raw, "@"):
				value, err = os.ReadFile(raw[1:])
			}
			if err != nil {
				return err
			}
			v, err := cl.SetEnv(ctx, id, env, name, string(value))
			if err != nil {
				return err
			}
			fmt.Fprintf(a.Out, "%s set in %s (version %s)\n", name, env, v)
			return nil
		}),
	}
	unset := &cobra.Command{
		Use: "unset NAME", Short: "Remove a variable", Args: args(1, 1),
		RunE: in(func(ctx context.Context, cl *cactus.Client, id string, pos []string) error {
			if err := cl.UnsetEnv(ctx, id, env, pos[0]); err != nil {
				return err
			}
			fmt.Fprintf(a.Out, "%s removed from %s\n", pos[0], env)
			return nil
		}),
	}
	var purge bool
	retire := &cobra.Command{
		Use: "retire", Short: "Stop serving an environment", Args: args(0, 0),
		// It does not ask, so it never applies to the selected project.
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, _ []string) error {
			id, err := a.here(ctx, cl, id)
			if err == errNoProject {
				return usageErr("no project: pass --project, since env retire does not use the selected one")
			}
			if err != nil {
				return err
			}
			n, err := cl.RetireEnv(ctx, id, env, purge)
			if err != nil {
				return err
			}
			fmt.Fprintf(a.Out, "%s retired (%d secrets removed); deploy its branch again to bring it back\n", env, n)
			return nil
		}),
	}
	retire.Flags().BoolVar(&purge, "secrets", false, "also delete the secrets of the environment")
	cmd.AddCommand(list, set, unset, retire)
	return cmd
}

// secretValue reads a value from the terminal without showing it, or from stdin.
func (a *App) secretValue(ctx context.Context, name string) ([]byte, error) {
	a.progress.Stop()
	if a.ReadSecret != nil {
		fmt.Fprintf(a.Err, "Value of %s: ", name)
		s, err := a.ReadSecret(ctx)
		fmt.Fprintln(a.Err)
		return []byte(s), err
	}
	const most = 64 << 10
	b, err := io.ReadAll(io.LimitReader(a.In, most+3))
	b = []byte(strings.TrimRight(string(b), "\r\n"))
	if err == nil && len(b) > most {
		return nil, fmt.Errorf("the value is longer than %d bytes", most)
	}
	return b, err
}
