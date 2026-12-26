package command

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cactus-platform/saguaro/cli/internal/gitstate"
	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// commit names what a deployment was made from.
func commit(d cactus.Deployment) string {
	s := gitstate.Short(d.Commit)
	if d.Dirty {
		s += " with changes"
	}
	return strings.TrimSpace(output.Clean(s))
}

// name is how people refer to a deployment.
func name(d cactus.Deployment) string {
	s := fmt.Sprintf("#%d", d.Number)
	if c := commit(d); c != "" {
		s += " (" + c + ")"
	}
	return s
}

func lasted(d cactus.Deployment) string {
	if d.FinishedAt == nil {
		return ""
	}
	return d.FinishedAt.Sub(d.StartedAt).Round(time.Second).String()
}

// findDeployment accepts an id, or a number with or without a #.
func findDeployment(ctx context.Context, cl *cactus.Client, project, ref string) (cactus.Deployment, error) {
	if uuid.MatchString(ref) {
		d, err := cl.Deployment(ctx, project, ref)
		return d.Deployment, err
	}
	n, err := strconv.Atoi(strings.TrimPrefix(ref, "#"))
	if err != nil || n < 1 {
		return cactus.Deployment{}, usageErr("%q is not the number or the id of a deployment", ref)
	}
	list, err := cl.Deployments(ctx, project, "", 1, n+1)
	if err != nil {
		return cactus.Deployment{}, err
	}
	if len(list) == 0 || list[0].Number != n {
		return cactus.Deployment{}, fmt.Errorf("the project has no deployment #%d", n)
	}
	return list[0], nil
}

func deploymentRows(list []cactus.Deployment) (rows [][]any) {
	for _, d := range list {
		rows = append(rows, []any{fmt.Sprintf("#%d", d.Number), cmp.Or(d.Environment, "-"), output.State(d.Status), d.Source, cmp.Or(commit(d), "-"),
			cmp.Or(output.Clean(d.By), "-"), when(&d.StartedAt), cmp.Or(lasted(d), "-")})
	}
	return rows
}

var deploymentHeader = []string{"NUMBER", "ENVIRONMENT", "STATUS", "SOURCE", "COMMIT", "BY", "STARTED", "TOOK"}

func (a *App) deploymentsCmd() *cobra.Command {
	var id, env string
	var limit int
	c := &cobra.Command{Use: "deployments", Short: "List who deployed what and how it went, newest first",
		Example: "  cactus deployments --env prod\n  cactus deployments show 48"}
	c.PersistentFlags().StringVar(&id, "project", "", "id or name of the project (default: the one of the directory, else of cactus project use)")
	c.Flags().StringVar(&env, "env", "", "only of this environment, tag or preview")
	c.Flags().IntVarP(&limit, "limit", "n", 20, "how many to show at most")
	show := a.asJSON(&cobra.Command{
		Use: "show <number or id>", Short: "Show one, and why it failed with the end of its output", Args: args(1, 1),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			id, err := a.target(ctx, cl, id, nil)
			if err != nil {
				return err
			}
			d, err := findDeployment(ctx, cl, id, pos[0])
			if err != nil {
				return err
			}
			full, err := cl.Deployment(ctx, id, d.ID)
			if err != nil {
				return err
			}
			return a.show(full, func(out output.Printer) error { return printDeployment(out, full) })
		}),
	})
	list := a.call(func(ctx context.Context, cl *cactus.Client, _ []string) error {
		if limit < 1 {
			return usageErr("--limit must be 1 or more")
		}
		id, err := a.target(ctx, cl, id, c.Flags().Lookup("env"))
		if err != nil {
			return err
		}
		list, err := cl.Deployments(ctx, id, env, limit, 0)
		if err != nil {
			return err
		}
		return a.show(list, func(out output.Printer) error {
			if len(list) == 0 {
				fmt.Fprintln(a.Err, "no deployment is recorded yet")
			}
			return out.Table(deploymentHeader, deploymentRows(list))
		})
	})
	c.AddCommand(show)
	c.Args = cobra.ArbitraryArgs
	c.RunE = func(c *cobra.Command, pos []string) error {
		if len(pos) > 0 {
			return unknown(c, pos[0])
		}
		return list(c, pos)
	}
	return a.asJSON(c)
}

func printDeployment(out output.Printer, d cactus.DeploymentDetail) error {
	rows := [][]any{
		{"Deployment", fmt.Sprintf("#%d", d.Number)}, {"Id", d.ID}, {"Environment", cmp.Or(d.Environment, "not known")},
		{"Status", output.State(d.Status)}, {"Source", d.Source}, {"Commit", cmp.Or(d.Commit, "not known")},
	}
	add := func(name, value string) {
		if value != "" {
			rows = append(rows, []any{name, output.Clean(value)})
		}
	}
	if d.Dirty {
		add("Changes", "some were not committed")
	}
	add("Ref", d.Ref)
	add("By", d.By)
	add("Started", when(&d.StartedAt))
	add("Took", lasted(d.Deployment))
	add("Reason", d.Reason)
	if err := out.List(rows); err != nil {
		return err
	}
	if len(d.Diagnostics) > 0 {
		fmt.Fprintf(out.W, "\nDiagnostics\n%s\n", indent(strings.Join(d.Diagnostics, "\n")))
	}
	switch {
	case d.Output != "":
		fmt.Fprintf(out.W, "\nEnd of the output\n%s\n", indent(d.Output))
	case d.OutputHidden:
		fmt.Fprint(out.W, "\nThe build has output, but reading it takes the right to read logs\n")
	}
	return nil
}

func indent(s string) string {
	return "  " + strings.ReplaceAll(strings.TrimRight(output.Clean(s), "\n"), "\n", "\n  ")
}

// shownOutput is how many lines of a failed build are shown at once.
const shownOutput = 40

// outcome is nil for a deployment that is live, and else says why it is not.
func (a *App) outcome(d cactus.DeploymentDetail) error {
	if d.Status == "ready" {
		if d.Environment != "" {
			fmt.Fprintf(a.Err, "deployment #%d is live in %s\n", d.Number, d.Environment)
		}
		return nil
	}
	reason := output.Clean(d.Reason)
	for _, s := range d.Diagnostics {
		if s = output.Clean(s); !strings.Contains(reason, s) {
			fmt.Fprintln(a.Err, s)
		}
	}
	if d.Output != "" {
		lines := strings.Split(strings.TrimRight(output.Clean(d.Output), "\n"), "\n")
		if n := len(lines) - shownOutput; n > 0 {
			fmt.Fprintf(a.Err, "... %d more lines: cactus deployments show %d\n", n, d.Number)
			lines = lines[n:]
		}
		fmt.Fprintln(a.Err, strings.Join(lines, "\n"))
	}
	return fmt.Errorf("deployment #%d failed: %s", d.Number, cmp.Or(reason, d.Status))
}

// earlier returns the deployment that a rollback of e goes to.
func earlier(ctx context.Context, cl *cactus.Client, project string, e cactus.Environment) (cactus.Deployment, error) {
	list, err := cl.Deployments(ctx, project, e.Name, 200, 0)
	if err != nil {
		return cactus.Deployment{}, err
	}
	i := slices.IndexFunc(list, func(d cactus.Deployment) bool {
		return d.Status == "ready" && (e.Deployment == nil || d.Release != e.Deployment.Release)
	})
	if i < 0 {
		return cactus.Deployment{}, fmt.Errorf("%s has no earlier deployment to go back to", e.Name)
	}
	return list[i], nil
}

func live(e cactus.Environment) string {
	if e.Deployment == nil {
		return "a deployment that was not recorded"
	}
	return name(*e.Deployment)
}

func (a *App) rollbackCmd() *cobra.Command {
	var id, env string
	var yes bool
	c := &cobra.Command{
		Use: "rollback [number or id]", Short: "Serve an earlier deployment again, without building", Args: args(0, 1),
		Long: `Serve an earlier deployment of an environment again, without building.

Without a deployment, go back to the last one with other code. The code, the settings
of cactus.yaml and the names of the variables come back. The values of secrets do
not. A rollback is a deployment too: a second one brings back what you left.`,
		Example: "  cactus rollback\n  cactus rollback 41 --env staging",
	}
	projectFlag(c, &id)
	c.Flags().StringVar(&env, "env", "prod", "the environment")
	c.Flags().BoolVar(&yes, "yes", false, "do not ask for confirmation")
	c.RunE = a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
		id, err := a.target(ctx, cl, id, c.Flags().Lookup("env"))
		if err != nil {
			return err
		}
		e, err := cl.Environment(ctx, id, env)
		if err != nil {
			return err
		}
		var to cactus.Deployment
		if len(pos) == 1 {
			to, err = findDeployment(ctx, cl, id, pos[0])
		} else {
			to, err = earlier(ctx, cl, id, e)
		}
		if err != nil {
			return err
		}
		if !yes {
			what := fmt.Sprintf("This makes %s serve %s from %s again, instead of %s.", env, name(to), when(&to.StartedAt), live(e))
			if err := a.confirm(ctx, what, env); err != nil {
				return err
			}
		}
		d, err := cl.Rollback(ctx, id, env, to.ID)
		if err != nil {
			return err
		}
		fmt.Fprintf(a.Out, "%s serves %s again, as deployment #%d\n", env, name(to), d.Number)
		return nil
	})
	return c
}

func (a *App) promoteCmd() *cobra.Command {
	var id string
	var yes bool
	c := &cobra.Command{
		Use: "promote <stage>", Short: "Serve in the next stage what this one serves, without building", Args: args(1, 1),
		Long: `Serve in the next stage what this one serves, without building.

The order comes from "stages" in cactus.yaml, as of the last deployment to the main
environment. The next stage gets the same code, with variables of its own.`,
		Example: "  cactus promote staging",
	}
	projectFlag(c, &id)
	c.Flags().BoolVar(&yes, "yes", false, "do not ask for confirmation")
	c.RunE = a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
		id, err := a.target(ctx, cl, id, nil)
		if err != nil {
			return err
		}
		from, err := cl.Environment(ctx, id, pos[0])
		if err != nil {
			return err
		}
		next, err := nextStage(ctx, cl, id, from.Name)
		if err != nil {
			return err
		}
		if from.Deployment == nil {
			return fmt.Errorf("%s was deployed before the platform recorded deployments: deploy to it again first", from.Name)
		}
		if !yes {
			now := "nothing yet"
			target, err := cl.Environment(ctx, id, next)
			var api *cactus.APIError
			if err == nil {
				now = live(target)
			} else if !errors.As(err, &api) || api.Status != 404 && api.Status != 403 {
				return err
			}
			what := fmt.Sprintf("This makes %s serve %s, as %s does. It serves %s now.", next, name(*from.Deployment), from.Name, now)
			if err := a.confirm(ctx, what, next); err != nil {
				return err
			}
		}
		d, err := cl.Promote(ctx, id, next, from.Name, from.Deployment.ID)
		if err != nil {
			return err
		}
		fmt.Fprintf(a.Out, "%s serves %s, as deployment #%d\n", next, name(*from.Deployment), d.Number)
		return nil
	})
	return c
}

// nextStage returns the stage after an environment.
func nextStage(ctx context.Context, cl *cactus.Client, project, from string) (string, error) {
	p, err := cl.Status(ctx, project)
	if err != nil {
		return "", err
	}
	i := slices.Index(p.Stages, from)
	switch {
	case len(p.Stages) == 0:
		if has, err := cl.HasDeployments(ctx); err == nil && !has {
			return "", fmt.Errorf("%s cannot promote: the platform must be upgraded", cl.BaseURL)
		}
		return "", errors.New(`the project has no stages: add a line such as "stages: [dev, prod]" to cactus.yaml, and deploy`)
	case i < 0:
		return "", fmt.Errorf("%s is not a stage: they are %s", from, strings.Join(p.Stages, ", "))
	case i == len(p.Stages)-1:
		return "", fmt.Errorf("%s is the last stage", from)
	}
	return p.Stages[i+1], nil
}

func (a *App) stackCmd() *cobra.Command {
	return a.asJSON(&cobra.Command{
		Use: "stack", Short: "Show whether the services that Cactus runs on work", Args: args(0, 0),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, _ []string) error {
			s, err := cl.Stack(ctx)
			if err != nil {
				return err
			}
			var down []string
			err = a.show(s, func(out output.Printer) error {
				var rows [][]any
				for _, x := range s.Services {
					ms := "-"
					if x.State != "not_set_up" {
						ms = fmt.Sprintf("%.1fms", x.TookMS)
					}
					rows = append(rows, []any{x.Name, output.State(strings.ReplaceAll(x.State, "_", " ")), ms, x.Needed})
				}
				return out.Table([]string{"SERVICE", "STATE", "TOOK", "NEEDED FOR"}, rows)
			})
			for _, x := range s.Services {
				if x.State == "down" {
					down = append(down, x.Name)
				}
			}
			if err == nil && len(down) > 0 {
				err = fmt.Errorf("not working: %s", strings.Join(down, ", "))
			}
			return err
		}),
	})
}
