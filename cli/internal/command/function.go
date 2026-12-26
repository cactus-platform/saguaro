package command

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cactus-platform/saguaro/cli/internal/flow"
	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

func (a *App) functionCmd() *cobra.Command {
	var id, env string
	cmd := parent(&cobra.Command{Use: "function", Short: "Look at functions, and at what a call of one goes through"})
	options := func(c *cobra.Command) *cobra.Command {
		projectFlag(c, &id)
		c.Flags().StringVar(&env, "env", "prod", "the environment, tag or preview")
		return a.asJSON(c)
	}
	list := &cobra.Command{Use: "list", Short: "List the functions of an environment", Args: args(0, 0)}
	list.RunE = a.call(func(ctx context.Context, cl *cactus.Client, _ []string) error {
		id, err := a.target(ctx, cl, id, list.Flags().Lookup("env"))
		if err != nil {
			return err
		}
		fs, err := cl.Functions(ctx, id, env, false)
		if err != nil {
			return err
		}
		return a.show(fs, func(out output.Printer) error {
			if len(fs) == 0 {
				fmt.Fprintf(a.Err, "%s serves no function that you may see\n", env)
			}
			var rows [][]any
			for _, f := range fs {
				about, _, _ := strings.Cut(output.Clean(f.Description), "\n")
				rows = append(rows, []any{f.Name, strings.Join(f.Routes, ", "), about})
			}
			return out.Table([]string{"FUNCTION", "ROUTES", "ABOUT"}, rows)
		})
	})
	show := &cobra.Command{
		Use: "show <name>", Short: "Show what a call goes through, from the request to the response", Args: args(1, 1),
		Example: "  cactus function show orders --env staging",
	}
	show.RunE = a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
		id, err := a.target(ctx, cl, id, show.Flags().Lookup("env"))
		if err != nil {
			return err
		}
		f, err := cl.Function(ctx, id, env, pos[0])
		if err != nil {
			return err
		}
		// Best effort: there may be no history, or no right to read it.
		seen, _ := cl.Map(ctx, cactus.Past{Project: id, Environment: env, Since: "24h"})
		calls := called(seen, id, env, f.Name)
		return a.show(struct {
			cactus.FunctionDetail
			Calls []string `json:"calls_seen"`
		}{f, calls}, func(out output.Printer) error {
			fmt.Fprintf(out.W, "%s in %s", f.Name, env)
			if f.File != "" {
				fmt.Fprintf(out.W, ", %s:%d", output.Clean(f.File), f.Line)
			}
			fmt.Fprintln(out.W)
			if f.Description != "" {
				fmt.Fprintln(out.W, output.Clean(f.Description))
			}
			fmt.Fprintln(out.W)
			if !f.Known() {
				fmt.Fprintf(a.Err, "the platform must be upgraded to show what a call goes through\n")
				return out.List([][]any{
					{"Routes", cmp.Or(strings.Join(f.Routes, ", "), "none")}, {"Visibility", strings.Join(f.Visibility, ", ")},
					{"Memory", cmp.Or(f.Resources.Memory, "the default")}, {"Timeout", cmp.Or(f.Resources.Timeout, "the default")}, {"Warm", f.Warm},
				})
			}
			width := 90
			if a.Terminal && a.Width != nil {
				width = min(a.Width(), 100)
			}
			lines, _ := flow.Draw(flow.Of(f, calls), width, flow.Style{Step: func(_ int, s string) string { return output.Clean(s) }})
			_, err := fmt.Fprintln(out.W, strings.Join(lines, "\n"))
			return err
		})
	})
	cmd.AddCommand(options(list), options(show))
	return cmd
}

// called names the functions that one was seen to call.
func called(m cactus.Map, project, env, function string) []string {
	out := []string{}
	for _, l := range m.Links {
		if l.From.Project != project || l.From.Environment != env || l.From.Function != function {
			continue
		}
		name := l.To.Function
		switch {
		case l.To.Hidden:
			name = "another project"
		case l.To.Project != project:
			name += " (another project)"
		case l.To.Environment != env:
			name += " in " + l.To.Environment
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}
