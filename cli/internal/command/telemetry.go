package command

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

const clock = "2006-01-02 15:04:05"

// past makes a command that reads the history of a project. most is how many
// rows it shows at first, or 0 when their number has no limit.
func (a *App) past(c *cobra.Command, most int, run func(ctx context.Context, cl *cactus.Client, p cactus.Past) error) (*cobra.Command, *cactus.Past) {
	p := &cactus.Past{}
	projectFlag(c, &p.Project)
	fs := c.Flags()
	fs.StringVar(&p.Environment, "env", "", "only this environment")
	fs.StringVar(&p.Function, "function", "", "only this function")
	fs.StringVar(&p.Since, "since", "", "a time such as 2026-01-31T10:00:00Z, or how long ago such as 2h")
	fs.StringVar(&p.Until, "until", "", "like --since")
	if most > 0 {
		fs.IntVarP(&p.Limit, "limit", "n", most, "how many to show at most")
	}
	c.Args = args(0, 0)
	c.RunE = a.call(func(ctx context.Context, cl *cactus.Client, _ []string) (err error) {
		if most > 0 && p.Limit < 1 {
			return usageErr("--limit must be 1 or more")
		}
		p.Function = functionName(p.Function)
		if p.Project, err = a.target(ctx, cl, p.Project, fs.Lookup("env")); err != nil {
			return err
		}
		return run(ctx, cl, *p)
	})
	return a.asJSON(c), p
}

func (a *App) callsCmd() *cobra.Command {
	c, p := a.past(&cobra.Command{
		Use: "calls", Short: "List past calls, newest first",
		Example: "  cactus calls --env prod --outcome error --since 1h",
	}, 20, func(ctx context.Context, cl *cactus.Client, p cactus.Past) error {
		switch p.Outcome {
		case "", "error", "refused", "slow", "cold":
		default:
			return usageErr("--outcome must be error, refused, slow or cold")
		}
		calls, err := cl.Calls(ctx, p)
		if err != nil {
			return err
		}
		return a.show(calls, func(out output.Printer) error {
			var rows [][]any
			for _, c := range calls {
				rows = append(rows, []any{c.Invocation, c.Time.Local().Format(clock), c.Environment, c.Function, c.Status, c.Start, took(c.Total), c.ErrorCode})
			}
			return out.Table([]string{"INVOCATION", "TIME", "ENVIRONMENT", "FUNCTION", "STATUS", "START", "TOOK", "ERROR"}, rows)
		})
	})
	c.Flags().StringVar(&p.Outcome, "outcome", "", "only these: error, refused, slow or cold")
	return c
}

func (a *App) statsCmd() *cobra.Command {
	c, p := a.past(&cobra.Command{
		Use: "stats", Short: "Sum up the calls of each function, over the last hour by default",
		Example: "  cactus stats --since 24h\n  cactus stats --function hello --step 5m",
	}, 0, func(ctx context.Context, cl *cactus.Client, p cactus.Past) error {
		stats, err := cl.Stats(ctx, p)
		if err != nil {
			return err
		}
		return a.show(stats, func(out output.Printer) error {
			header := []string{"ENVIRONMENT", "FUNCTION", "CALLS", "ERRORS", "REFUSED", "COLD", "CACHED", "P50", "P95", "P99"}
			if p.Step != "" {
				header = append([]string{"TIME"}, header...)
			}
			var rows [][]any
			for _, s := range stats {
				row := []any{s.Environment, s.Function, s.Calls, s.Errors, s.Refused, s.Cold, s.Cached, took(int64(s.P50)), took(int64(s.P95)), took(int64(s.P99))}
				if p.Step != "" {
					at := ""
					if s.Time != nil {
						at = s.Time.Local().Format(clock)
					}
					row = append([]any{at}, row...)
				}
				rows = append(rows, row)
			}
			return out.Table(header, rows)
		})
	})
	c.Flags().StringVar(&p.Step, "step", "", "one row for each of these times, in whole minutes such as 5m")
	return c
}

func (a *App) usageCmd() *cobra.Command {
	c, _ := a.past(&cobra.Command{Use: "usage", Short: "Show the CPU and memory of instances, newest first"}, 20,
		func(ctx context.Context, cl *cactus.Client, p cactus.Past) error {
			usage, err := cl.Usage(ctx, p)
			if err != nil {
				return err
			}
			return a.show(usage, func(out output.Printer) error {
				var rows [][]any
				for _, u := range usage {
					rows = append(rows, []any{u.Time.Local().Format(clock), u.Environment, u.Function, u.Instance, fmt.Sprintf("%.1f%%", u.CPU), fmt.Sprintf("%.1f MiB", float64(u.Memory)/(1<<20))})
				}
				return out.Table([]string{"TIME", "ENVIRONMENT", "FUNCTION", "INSTANCE", "CPU", "MEMORY"}, rows)
			})
		})
	return c
}

func (a *App) traceCmd() *cobra.Command {
	return a.asJSON(&cobra.Command{
		Use: "trace <trace or invocation id>", Short: "Show the steps of a call, and of the calls it made", Args: args(1, 1),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			spans, err := cl.Trace(ctx, pos[0])
			if err != nil {
				return err
			}
			return a.show(spans, func(out output.Printer) error {
				printTrace(out.W, spans)
				return nil
			})
		}),
	})
}

// printTrace writes spans as a tree. Those whose parent is not there, since the
// caller may not see it, are at the top.
func printTrace(w io.Writer, spans []cactus.Span) {
	spans = slices.Clone(spans)
	slices.SortStableFunc(spans, func(a, b cactus.Span) int { return a.Time.Compare(b.Time) })
	known, children := map[string]bool{}, map[string][]cactus.Span{}
	for _, s := range spans {
		known[s.ID] = true
	}
	for _, s := range spans {
		parent := s.Parent
		if !known[parent] {
			parent = ""
		}
		children[parent] = append(children[parent], s)
	}
	var begin time.Time
	if len(spans) > 0 {
		begin = spans[0].Time
	}
	var show func(parent string, depth int)
	show = func(parent string, depth int) {
		for _, s := range children[parent] {
			name := strings.Repeat("  ", depth) + s.Name
			if s.Name == s.Function { // the call itself, not one of its steps
				name += " in " + s.Environment
			}
			line := fmt.Sprintf("%-40s %10s  at %s", name, took(s.Took), s.Time.Sub(begin))
			if s.Error != "" {
				line += "  " + s.Error
			}
			fmt.Fprintln(w, line)
			if s.ID != "" {
				show(s.ID, depth+1)
			}
		}
	}
	show("", 0)
}
