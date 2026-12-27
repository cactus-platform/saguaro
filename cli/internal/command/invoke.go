package command

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

func (a *App) invokeCmd() *cobra.Command {
	var id, method, data string
	var debug, byName bool
	c := &cobra.Command{
		Use: "invoke <alias> [path]", Short: "Call a function", Args: args(1, 2),
		Long: `Call a function. The reply goes to stdout, and what is said about it to stderr.

The alias is an environment such as prod, a tag, or preview/<owner>/<name>/<pr>.`,
		Example: "  cactus invoke prod 'hello?name=ada'\n  cactus invoke prod orders --data '{\"item\": 1}'\n  cactus invoke dev orders --data @order.json --debug\n  cactus invoke dev AdminController::set_admin",
	}
	projectFlag(c, &id)
	c.Flags().StringVar(&method, "method", "", "HTTP method (default: POST with --data, otherwise GET)")
	c.Flags().StringVar(&data, "data", "", "JSON payload, or @file, or @- for stdin")
	c.Flags().BoolVar(&debug, "debug", false, "show everything about the call (the environment must not be restricted, and telemetry.debug_keep must be set)")
	c.Flags().BoolVar(&byName, "by-name", false, "the path is the name of a function, called whatever its routes are")
	c.RunE = a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
		path := ""
		if len(pos) > 1 {
			path = pos[1]
		}
		id, err := a.target(ctx, cl, id, nil)
		if err != nil {
			return err
		}
		payload, err := a.payload(data)
		if err != nil {
			return err
		}
		if strings.Contains(path, "::") && !strings.Contains(path, "/") && method == "" {
			byName = true // no route looks like that
		}
		if byName {
			path = functionName(path)
		}
		if byName && (path == "" || method != "") {
			return usageErr("--by-name needs the name of a function, and goes without --method")
		}
		m := strings.ToUpper(method)
		if m == "" {
			m = "GET"
			if len(payload) > 0 {
				m = "POST"
			}
		}
		out := &lines{w: a.Out, stop: a.progress.Stop}
		a.progress.Start("calling " + pos[0] + "/" + strings.TrimPrefix(path, "/"))
		var r cactus.Reply
		if byName {
			r, err = cl.InvokeByName(ctx, id, pos[0], path, payload, debug, out)
		} else {
			r, err = cl.Invoke(ctx, id, pos[0], m, path, payload, debug, out)
		}
		out.end()
		if err != nil {
			return err
		}
		if r.InvocationID != "" {
			fmt.Fprintf(a.Err, "invocation %s, status %d\n", r.InvocationID, r.Status)
		}
		if debug && !r.Xray {
			fmt.Fprintln(a.Err, "this call was not a debug call: the environment is restricted, the setting telemetry.debug_keep is 0s, or you may not read its logs")
		}
		if r.Xray {
			soon, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if x, err := cl.Xray(soon, r.InvocationID); err != nil {
				fmt.Fprintf(a.Err, "its X-ray cannot be read: %v\n", err)
			} else {
				printXray(a.Err, x, "")
			}
		}
		if r.Status/100 != 2 {
			return fmt.Errorf("the function answered %d", r.Status)
		}
		return nil
	})
	return c
}

// functionName also takes the name of a method as it is written in some languages:
// AdminController::set_admin is the function AdminController.set_admin.
func functionName(s string) string { return strings.ReplaceAll(s, "::", ".") }

func (a *App) payload(v string) ([]byte, error) {
	switch {
	case v == "":
		return nil, nil
	case v == "@-":
		a.progress.Stop()
		const most = 1 << 20
		b, err := io.ReadAll(io.LimitReader(a.In, most+1))
		if err == nil && len(b) > most {
			return nil, fmt.Errorf("the payload is longer than %d bytes", most)
		}
		return b, err
	case strings.HasPrefix(v, "@"):
		return os.ReadFile(v[1:])
	}
	return []byte(v), nil
}

// lines writes through, and ends a text that has no newline of its own.
type lines struct {
	w    io.Writer
	stop func() // before the first output, which may end in the middle of a line
	last byte
}

func (l *lines) Write(p []byte) (int, error) {
	if len(p) > 0 {
		l.stop()
		l.last = p[len(p)-1]
	}
	return l.w.Write(p)
}

func (l *lines) end() {
	if l.last != 0 && l.last != '\n' {
		fmt.Fprintln(l.w)
	}
}

// took writes a time in microseconds for people.
func took(us int64) string { return (time.Duration(us) * time.Microsecond).String() }

// printXray writes a debug call for people to read, and the calls it made below it.
func printXray(w io.Writer, x *cactus.Xray, indent string) {
	say := func(format string, args ...any) { fmt.Fprintf(w, indent+format+"\n", args...) }
	say("%s in %s: status %d, %s", x.Function, x.Environment, x.Status, took(x.Total))
	start := x.Start
	if x.Why != "" {
		start += " (" + x.Why + ")"
	}
	if start != "" {
		say("  start    %s", start)
	}
	if x.Failed != "" {
		say("  refused  at %s: %s", x.Failed, x.ErrorCode)
	} else if x.ErrorCode != "" {
		say("  error    %s", x.ErrorCode)
	}
	if x.Decision != "" {
		say("  access   %s", x.Decision)
	}
	if x.Exit != "" {
		say("  instance %s", x.Exit)
	}
	for _, s := range x.Steps {
		name := s.Stage
		if s.Part {
			name = "  " + name
		}
		say("  %-14s %10s  at %s", name, took(s.Took), took(s.At))
	}
	for _, text := range []string{x.Error, x.Stack} {
		for l := range strings.Lines(text) {
			say("  | %s", strings.TrimRight(l, "\n"))
		}
	}
	for _, l := range x.Logs {
		say("  > %s", l.Message)
	}
	for _, c := range x.Calls {
		printXray(w, c, indent+"    ")
	}
}
