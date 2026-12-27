package command

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

func (a *App) logsCmd() *cobra.Command {
	var p cactus.Past
	var follow bool
	c := &cobra.Command{
		Use: "logs", Short: "Show function logs", Args: args(0, 0),
		Example: "  cactus logs -f\n  cactus logs --env prod --function hello --since 2h --level error",
	}
	projectFlag(c, &p.Project)
	fs := c.Flags()
	fs.StringVar(&p.Function, "function", "", "only this function")
	fs.StringVar(&p.Invocation, "invocation", "", "only this invocation")
	fs.StringVar(&p.Environment, "env", "", "only this environment")
	fs.StringVar(&p.Level, "level", "", "only this level, such as error, for lines that are JSON")
	fs.StringVar(&p.Since, "since", "", "a time, or how long ago such as 2h: also reads the lines that were kept")
	fs.StringVar(&p.Until, "until", "", "like --since")
	fs.StringVar(&p.Contains, "grep", "", "only lines containing this text")
	fs.BoolVarP(&follow, "follow", "f", false, "keep streaming new lines")
	fs.IntVarP(&p.Limit, "lines", "n", 50, "how many past lines to show first")
	fs.BoolVar(&a.json, "json", false, "print one JSON object per line")
	c.RunE = a.call(func(ctx context.Context, cl *cactus.Client, _ []string) (err error) {
		if p.Project, err = a.target(ctx, cl, p.Project, fs.Lookup("env")); err != nil {
			return err
		}
		p.Function = functionName(p.Function)
		show := func(l cactus.LogLine) {
			a.progress.Stop()
			if a.json {
				b, _ := json.Marshal(l)
				fmt.Fprintln(a.Out, string(b))
				return
			}
			inv := l.Invocation
			if len(inv) > 8 {
				inv = inv[len(inv)-8:]
			}
			fmt.Fprintf(a.Out, "%s %-12s %-8s %s\n", l.Time.Local().Format("15:04:05.000"), l.Function, inv, l.Message)
		}
		if p.Since != "" || p.Until != "" {
			if follow {
				return usageErr("--since and --until cannot follow")
			}
			past, err := cl.Lines(ctx, p)
			for _, l := range past {
				show(l)
			}
			return err
		}
		if follow {
			a.progress.Start("waiting for new lines")
		}
		f := cactus.LogFilter{Project: p.Project, Environment: p.Environment, Function: p.Function, Invocation: p.Invocation, Contains: p.Contains, Level: p.Level, Backlog: p.Limit}
		return cl.Logs(ctx, f, follow, 800*time.Millisecond, show)
	})
	return c
}
