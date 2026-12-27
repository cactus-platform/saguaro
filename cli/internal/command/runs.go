package command

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cactus-platform/saguaro/cli/internal/ops"
	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

var runStates = []string{"waiting", "running", "succeeded", "failed", "canceled"}

func (a *App) runsCmd() *cobra.Command {
	var id string
	var q cactus.RunQuery
	c := &cobra.Command{Use: "runs", Short: "List what schedules and queues started, newest first",
		Example: "  cactus runs --state failed\n  cactus runs show 0198c5a0-7f1e-7000-8000-000000000001\n  cactus runs start clean --env staging"}
	c.PersistentFlags().StringVar(&id, "project", "", "id or name of the project (default: the one of the directory, else of cactus project use)")
	c.Flags().StringVar(&q.Environment, "env", "", "only of this environment")
	c.Flags().StringVar(&q.Function, "function", "", "only of this function")
	c.Flags().StringVar(&q.State, "state", "", "only those that are "+strings.Join(runStates, ", "))
	c.Flags().StringVar(&q.Before, "before", "", "only older ones than the run with this id")
	c.Flags().IntVarP(&q.Limit, "limit", "n", 20, "how many to show at most")
	list := a.call(func(ctx context.Context, cl *cactus.Client, _ []string) error {
		if q.Limit < 1 {
			return usageErr("--limit must be 1 or more")
		}
		if q.State != "" && !slices.Contains(runStates, q.State) {
			return usageErr("--state is one of %s", strings.Join(runStates, ", "))
		}
		project, err := a.target(ctx, cl, id, c.Flags().Lookup("env"))
		if err != nil {
			return err
		}
		q.Function = functionName(q.Function)
		runs, err := cl.Runs(ctx, project, q)
		if err != nil {
			return err
		}
		return a.show(runs, func(out output.Printer) error {
			if len(runs) == 0 {
				fmt.Fprintln(a.Err, "there are no such runs")
			}
			var rows [][]any
			for _, r := range runs {
				rows = append(rows, []any{r.ID, r.Environment, runOf(r), startedBy(r), output.State(r.State), r.Attempts, ops.When(&r.CreatedAt), cmp.Or(output.Clean(r.ErrorCode), "-")})
			}
			return out.Table([]string{"RUN", "ENVIRONMENT", "FUNCTION", "STARTED BY", "STATE", "ATTEMPTS", "CREATED", "ERROR"}, rows)
		})
	})
	show := a.asJSON(&cobra.Command{Use: "show <id>", Short: "Show one with its input, result and attempts", Args: args(1, 1),
		RunE: a.oneRun(&id, func(ctx context.Context, cl *cactus.Client, project, run string) error {
			r, err := cl.Run(ctx, project, run)
			if err != nil {
				return err
			}
			return a.show(r, func(out output.Printer) error { return printRun(out, r) })
		})})
	cancel := &cobra.Command{Use: "cancel <id>", Short: "Cancel one that is not over", Args: args(1, 1),
		RunE: a.oneRun(&id, func(ctx context.Context, cl *cactus.Client, project, run string) error {
			if err := cl.CancelRun(ctx, project, run); err != nil {
				return err
			}
			fmt.Fprintln(a.Err, "canceled")
			return nil
		})}
	restart := &cobra.Command{Use: "restart <id>", Short: "Begin one that is over again, with the same input", Args: args(1, 1),
		RunE: a.oneRun(&id, func(ctx context.Context, cl *cactus.Client, project, run string) error {
			next, err := cl.RestartRun(ctx, project, run)
			if err != nil {
				return err
			}
			fmt.Fprintln(a.Out, next)
			return nil
		})}
	c.AddCommand(show, cancel, restart, a.runsStartCmd(&id))
	c.Args = cobra.ArbitraryArgs
	c.RunE = func(c *cobra.Command, pos []string) error {
		if len(pos) > 0 {
			return unknown(c, pos[0])
		}
		return list(c, pos)
	}
	return a.asJSON(c)
}

func (a *App) oneRun(id *string, do func(ctx context.Context, cl *cactus.Client, project, run string) error) func(*cobra.Command, []string) error {
	return a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
		if !uuid.MatchString(pos[0]) {
			return usageErr("%q is not the id of a run", pos[0])
		}
		project, err := a.target(ctx, cl, *id, nil)
		if err != nil {
			return err
		}
		return do(ctx, cl, project, pos[0])
	})
}

func (a *App) runsStartCmd(id *string) *cobra.Command {
	var env, data string
	var delay time.Duration
	c := &cobra.Command{Use: "start <function>", Short: "Run a function without waiting for it, and print the id of the run", Args: args(1, 1),
		Example: "  cactus runs start clean\n  cactus runs start mail.send --data '{\"to\": \"ada\"}' --delay 10m"}
	c.Flags().StringVar(&env, "env", "prod", "the environment")
	c.Flags().StringVar(&data, "data", "", "its input: a JSON object, or @file, or @- for stdin")
	c.Flags().DurationVar(&delay, "delay", 0, "wait this long first, such as 10m")
	c.RunE = a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
		if delay < 0 {
			return usageErr("--delay cannot be negative")
		}
		input, err := a.payload(data)
		if err != nil {
			return err
		}
		var object map[string]json.RawMessage
		if len(input) > 0 && (json.Unmarshal(input, &object) != nil || object == nil) {
			return usageErr("the input of a run is a JSON object")
		}
		project, err := a.target(ctx, cl, *id, c.Flags().Lookup("env"))
		if err != nil {
			return err
		}
		run, err := cl.StartRun(ctx, project, env, functionName(pos[0]), input, delay)
		if err != nil {
			return err
		}
		fmt.Fprintln(a.Out, run)
		return nil
	})
	return c
}

func runOf(r cactus.Run) string {
	if r.Function == "" { // it did not begin, so nobody looked who takes the queue
		return "-"
	}
	return output.Clean(r.Function)
}

func startedBy(r cactus.Run) string {
	switch r.Kind {
	case "cron":
		return "schedule"
	case "queue":
		return "queue " + output.Clean(r.Queue)
	}
	return "call"
}

func printRun(out output.Printer, r cactus.Run) error {
	rows := [][]any{{"Run", r.ID}, {"Function", runOf(r)}, {"Environment", r.Environment}, {"State", output.State(r.State)}, {"Started by", startedBy(r)}}
	add := func(name, value string) {
		if value != "" {
			rows = append(rows, []any{name, output.Clean(value)})
		}
	}
	if r.Canceling && r.State == "running" {
		add("Note", "it is being canceled")
	}
	if r.ScheduledAt != nil {
		add("Scheduled for", ops.When(r.ScheduledAt))
	}
	add("Created", ops.When(&r.CreatedAt))
	if r.State == "waiting" {
		add("Due", ops.When(&r.DueAt))
	}
	if r.FinishedAt != nil {
		add("Finished", ops.When(r.FinishedAt))
	}
	add("After run", r.Parent)
	if r.ErrorCode != "" {
		add("Error", r.ErrorCode+": "+r.Error)
	}
	if err := out.List(rows); err != nil {
		return err
	}
	for _, d := range []struct {
		name string
		data json.RawMessage
	}{{"Input", r.Input}, {"Result", r.Result}} {
		if len(d.data) > 0 {
			fmt.Fprintf(out.W, "\n%s\n%s\n", d.name, indent(string(d.data)))
		}
	}
	if len(r.History) == 0 {
		return nil
	}
	fmt.Fprintln(out.W, "\nAttempts")
	var attempts [][]any
	for _, t := range r.History {
		took := "-"
		if t.FinishedAt != nil {
			took = t.FinishedAt.Sub(t.StartedAt).Round(time.Millisecond).String()
		}
		attempts = append(attempts, []any{t.Number, ops.When(&t.StartedAt), took, cmp.Or(t.Outcome, "running"), cmp.Or(t.Invocation, "-"),
			output.Clean(strings.Trim(t.ErrorCode+": "+t.Error, ": "))})
	}
	return out.Table([]string{"ATTEMPT", "STARTED", "TOOK", "OUTCOME", "INVOCATION", "ERROR"}, attempts)
}
