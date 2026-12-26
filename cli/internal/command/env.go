package command

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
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
	var yes bool
	load := &cobra.Command{
		Use: "import <file>", Short: "Set every variable of a file such as .env", Args: args(1, 1),
		Long: `Set every variable of a file such as .env, after asking.

The file has lines such as NAME=value. Comments, "export" and quotes are understood,
and a value in quotes can span lines. Other variables in a value are not replaced.`,
		Example: "  cactus env import .env --env staging",
		RunE: in(func(ctx context.Context, cl *cactus.Client, id string, pos []string) error {
			b, err := os.ReadFile(pos[0])
			if err != nil {
				return err
			}
			vars, err := parseEnv(string(b))
			if err != nil {
				return fmt.Errorf("%s: %w", pos[0], err)
			}
			if err := checkVariables(vars); err != nil {
				return fmt.Errorf("%s: %w; nothing was set", pos[0], err)
			}
			if len(vars) == 0 {
				return fmt.Errorf("%s has no variables", pos[0])
			}
			names := make([]string, len(vars))
			for i, v := range vars {
				names[i] = v.Name
			}
			if !yes {
				a.progress.Stop()
				fmt.Fprintf(a.Err, "This sets %d variables in %s, and replaces those that exist:\n  %s\nContinue? [y/N] ", len(vars), env, strings.Join(names, ", "))
				if !a.agreed(ctx) {
					return errors.New("nothing was set")
				}
			}
			for i, v := range vars {
				if _, err := cl.SetEnv(ctx, id, env, v.Name, v.Value); err != nil {
					return fmt.Errorf("%s could not be set: %w (set: %s; not set: %s)", v.Name, err, first(strings.Join(names[:i], ", "), "none"), strings.Join(names[i:], ", "))
				}
			}
			fmt.Fprintf(a.Out, "%d variables set in %s\n", len(vars), env)
			return nil
		}),
	}
	load.Flags().BoolVar(&yes, "yes", false, "do not ask")
	diff := a.asJSON(&cobra.Command{
		Use: "diff <environment> <environment>", Short: "Compare the variable names of two environments, never the values", Args: args(2, 2),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			id, err := a.target(ctx, cl, id, nil)
			if err != nil {
				return err
			}
			var sets [2][]string
			for i, e := range pos {
				if sets[i], err = cl.EnvNames(ctx, id, e); err != nil {
					return fmt.Errorf("%s: %w", e, err)
				}
			}
			only := func(x, y []string) []string {
				return slices.DeleteFunc(append([]string{}, x...), func(n string) bool { return slices.Contains(y, n) })
			}
			left, right := only(sets[0], sets[1]), only(sets[1], sets[0])
			return a.show(map[string]any{"only_in": map[string][]string{pos[0]: left, pos[1]: right}, "in_both": len(sets[0]) - len(left)}, func(out output.Printer) error {
				var rows [][]any
				for _, n := range left {
					rows = append(rows, []any{n, "missing in " + pos[1]})
				}
				for _, n := range right {
					rows = append(rows, []any{n, "missing in " + pos[0]})
				}
				slices.SortFunc(rows, func(x, y []any) int { return strings.Compare(x[0].(string), y[0].(string)) })
				fmt.Fprintf(a.Err, "%d names are in both; values are not compared\n", len(sets[0])-len(left))
				return out.List(rows)
			})
		}),
	})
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
	cmd.AddCommand(list, set, unset, load, diff, retire)
	return cmd
}

const maxValue = 64 << 10

var varName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// checkVariables refuses what the API would, before the first one is sent.
func checkVariables(vars []variable) error {
	var problems []string
	for _, v := range vars {
		switch {
		case !varName.MatchString(v.Name):
			problems = append(problems, fmt.Sprintf("%q is not a name for a variable", v.Name))
		case strings.HasPrefix(strings.ToUpper(v.Name), "CACTUS_"):
			problems = append(problems, v.Name+" is reserved for Cactus")
		case v.Value == "":
			problems = append(problems, v.Name+" has no value")
		case len(v.Value) > maxValue:
			problems = append(problems, fmt.Sprintf("the value of %s is longer than %d bytes", v.Name, maxValue))
		}
	}
	if len(problems) == 0 {
		return nil
	}
	return errors.New(strings.Join(problems, ", "))
}

// agreed reads the answer to a question. No answer is a no.
func (a *App) agreed(ctx context.Context) bool {
	typed, _ := wait(ctx, func() (string, error) { return bufio.NewReader(a.In).ReadString('\n') })
	switch strings.ToLower(strings.TrimSpace(typed)) {
	case "y", "yes":
		return true
	}
	return false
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
	b, err := io.ReadAll(io.LimitReader(a.In, maxValue+3))
	b = []byte(strings.TrimRight(string(b), "\r\n"))
	if err == nil && len(b) > maxValue {
		return nil, fmt.Errorf("the value is longer than %d bytes", maxValue)
	}
	return b, err
}
