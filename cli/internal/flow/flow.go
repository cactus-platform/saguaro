// Package flow lays out what a call of a function goes through, from the request
// to the response, for "cactus function show" and for the TUI.
package flow

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// Step is one thing that a call goes through.
type Step struct {
	Name  string
	Lines []string
	// Else is how a call can end here, empty when it cannot.
	Else string
	// Off steps are not declared: nothing happens there.
	Off bool
	// Inside steps run in the instance of the function.
	Inside bool
	// Warn marks what is worth a second look.
	Warn bool
	// About explains the step, and Doc is the page that says more.
	About string
	Doc   string
	// Stages are those of a call, as Cactus times them, that belong here.
	Stages []string
}

// Names of the steps.
const (
	Entrypoint  = "ENTRYPOINT"
	Access      = "ACCESS"
	Cache       = "CACHE"
	Instance    = "INSTANCE"
	Auth        = "AUTH"
	Middlewares = "MIDDLEWARES"
	Message     = "MESSAGE"
	Handler     = "HANDLER"
	Response    = "RESPONSE"
	Session     = "SESSION"
	Steps       = "STEPS"
	Runs        = "RUNS"
)

const docs = "https://github.com/cactus-platform/cactus/blob/main/docs/"

// Socket reports whether f talks over a WebSocket.
func Socket(f cactus.FunctionDetail) bool {
	return slices.ContainsFunc(f.Entries, func(e cactus.Entry) bool { return e.Kind == "websocket" })
}

// Of returns the steps of a call of f in their order. calls are the functions
// that f was seen to call.
func Of(f cactus.FunctionDetail, calls []string) []Step {
	socket := Socket(f)
	entry := Step{Name: Entrypoint, Lines: slices.Clone(f.Routes), Doc: docs + "build/calling-functions.md", Stages: []string{"resolve"},
		About: "The ways to call the function. Every function can also be called by its name."}
	for _, e := range f.Entries {
		if e.Kind != "http" && e.Kind != "websocket" {
			entry.Lines = append(entry.Lines, start(e))
		}
	}
	if len(entry.Lines) == 0 {
		entry.Lines = []string{"by its name only"}
	}

	public := len(f.Visibility) == 0 || slices.Contains(f.Visibility, "public")
	access := Step{Name: Access, Else: "404", Doc: docs + "access.md#calling-a-function", Stages: []string{"access", "settings"},
		Lines: []string{"visibility: " + cmp.Or(strings.Join(f.Visibility, ", "), "public")},
		About: "Cactus checks who is calling before anything starts. A refusal looks like a function that does not exist, so that it reveals nothing."}
	if public {
		access.Else = ""
		if f.Auth == "" {
			access.Warn = true
			access.Lines = append(access.Lines, "anyone may call this")
		}
	}

	if f.Workflow != nil && !f.Workflow.Code {
		steps := []Step{entry, access, {Name: Steps, Lines: plan(f.Workflow.Steps), Doc: docs + "workflows.md",
			About: "Cactus goes through the steps itself: every call is a run of its own, and nothing waits in an instance. A request gets the id of the run."}}
		if len(f.OnSuccess)+len(f.OnError) > 0 {
			steps = append(steps, Step{Name: Runs, Lines: destinations(f), Doc: docs + "runs.md", About: "Where the result of the whole workflow goes."})
		}
		return steps
	}

	cache := Step{Name: Cache, Lines: []string{"off"}, Off: f.Cache == "", Doc: docs + "cache.md", Stages: []string{"cache"},
		About: "With a cache, the reply to a GET is served again without running the function. What runs in the instance, such as auth, does not run then."}
	if f.Cache != "" {
		cache.Lines = []string{"GET replies for " + f.Cache}
		if len(f.Vary) > 0 {
			cache.Lines = append(cache.Lines, "one for each "+strings.Join(f.Vary, ", "))
		}
	}

	limits := []string{fmt.Sprintf("warm %d", f.Warm)}
	add := func(s string) {
		if s != "" {
			limits = append(limits, s)
		}
	}
	add(f.Resources.Memory)
	if f.Resources.CPU != "" {
		add("cpu " + f.Resources.CPU)
	}
	add("timeout " + cmp.Or(f.Resources.Timeout, "of the platform"))
	reach := "network " + cmp.Or(f.Network, "isolated")
	if n := f.Resources.MaxConcurrency; n > 0 {
		reach += fmt.Sprintf(", %d calls at a time", n)
	}
	instance := Step{Name: Instance, Lines: []string{strings.Join(limits, ", "), reach}, Else: "502, 504", Doc: docs + "architecture/life-of-a-call.md",
		Stages: []string{"environment", "instance", "secrets", "create", "ready"},
		About:  "An idle instance takes the call, or a new one starts: a cold start. It serves one call at a time. 502 when it cannot start, 504 when the call takes longer than its timeout."}
	if f.Resources.MaxConcurrency > 0 {
		instance.Else = "429, 502, 504"
	}

	auth := Step{Name: Auth, Lines: []string{"none"}, Off: f.Auth == "", Inside: true, Doc: docs + "access.md",
		About: "Code of the function that checks the request itself, before the rest. Its time is part of the handler's."}
	if f.Auth != "" {
		auth.Lines, auth.Else = []string{f.Auth}, "401"
	}

	handler := Step{Name: Handler, Lines: []string{signature(f)}, Else: "500", Inside: true, Doc: docs + "get-started/first-function.md", Stages: []string{"handler"},
		About: "Your code. What it raises becomes a 500, and is in the log."}
	if len(calls) > 0 {
		handler.Lines = append(handler.Lines, "called: "+strings.Join(calls, ", "))
		handler.About += " The functions it called were seen lately; code that did not run is not among them."
	}

	if socket {
		access.About += " It is checked once, when the client connects."
		auth.About = "It runs once, when the client connects."
		message := Step{Name: Message, Inside: true, Lines: []string{"each message is a call of its own"}, Doc: docs + "realtime.md",
			About: "Every message of the client calls the handler. Middlewares do not exist for WebSockets."}
		session := Step{Name: Session, Lines: []string{"kept in the store between messages"}, Doc: docs + "realtime.md",
			About: "What the function remembers of the connection. It ends with it."}
		if f.Stateful {
			message.Lines = []string{"all messages go to one long call"}
			session.Lines = []string{"in the memory of the instance"}
			session.About = "The connection has an instance of its own, and what it remembers ends with it."
		}
		return []Step{entry, access, instance, auth, message, handler,
			{Name: Response, Lines: []string{"messages to the client"}, Doc: docs + "realtime.md", Stages: []string{"reply"}, About: "What the handler returns or sends goes back over the connection."},
			session}
	}

	middlewares := Step{Name: Middlewares, Lines: chain(f), Off: len(f.Middlewares) == 0, Inside: true, Doc: docs + "get-started/first-function.md",
		About: "Code around the handler. A chained one wraps it, so the response goes back through it. Those of a group run at the same time, and only before it. Their time is part of the handler's."}
	if middlewares.Off {
		middlewares.Lines = []string{"none"}
	}
	response := Step{Name: Response, Lines: []string{"JSON, 200 by default"}, Doc: docs + "build/calling-functions.md", Stages: []string{"reply"},
		About: "What the handler returns, as JSON unless it chose something else."}
	if f.Return != "" {
		response.Lines = []string{f.Return + ", 200 by default"}
	}
	steps := []Step{entry, access, cache, instance, auth, middlewares, handler, response}
	if f.Retries != nil {
		steps = append(steps, Step{Name: Runs, Lines: ends(f), Doc: docs + "runs.md",
			About: "What happens when a schedule, a queue or a webhook started the function, and nobody waits for the answer. A 429 or 503 only makes it wait."})
	}
	return steps
}

// start tells what a trigger that is no request does.
func start(e cactus.Entry) string {
	switch e.Kind {
	case "cron":
		return "schedule " + e.Params["schedule"] + ", " + cmp.Or(e.Params["timezone"], "UTC")
	case "queue":
		return "queue " + e.Params["name"]
	case "webhook":
		return "webhook of " + e.Params["provider"] + ", signed with " + e.Params["secret"]
	}
	return e.Kind
}

// ends draws where the result of a Run goes.
func ends(f cactus.FunctionDetail) []string {
	lines := []string{"no retries"}
	if n := *f.Retries; n > 0 {
		lines = []string{fmt.Sprintf("tried again %d times after an error", n)}
	}
	return append(lines, destinations(f)...)
}

// plan draws the steps of a workflow.
func plan(steps []cactus.WorkflowStep) (lines []string) {
	for _, s := range steps {
		line := s.Name + ": "
		if s.WaitFor != nil {
			line += "wait for " + s.WaitFor.Event
			if s.WaitFor.Timeout != "" {
				line += ", " + s.WaitFor.Timeout + " at most"
			}
		} else {
			line += "call " + s.Call
		}
		if len(s.After) > 0 {
			line += ", after " + strings.Join(s.After, ", ")
		}
		if s.If != "" {
			line += ", if " + s.If
		}
		if s.OnError != "" {
			line += ", on error " + s.OnError
		}
		lines = append(lines, line)
	}
	return lines
}

func destinations(f cactus.FunctionDetail) (lines []string) {
	for _, d := range []struct {
		name string
		to   []cactus.Entry
	}{{"on success", f.OnSuccess}, {"on error", f.OnError}} {
		var names []string
		for _, e := range d.to {
			names = append(names, e.Kind+" "+e.Params["name"])
		}
		if len(names) > 0 {
			lines = append(lines, d.name+": "+strings.Join(names, ", "))
		}
	}
	return lines
}

// chain draws the middlewares in their order, with groups next to each other.
func chain(f cactus.FunctionDetail) (lines []string) {
	n := 0
	drawn := map[string]bool{}
	for _, m := range f.Middlewares {
		if drawn[m] {
			continue
		}
		n++
		group := slices.IndexFunc(f.MiddlewareGroups, func(g []string) bool { return len(g) > 1 && slices.Contains(g, m) })
		if group < 0 {
			lines = append(lines, fmt.Sprintf("%d  %s, wraps the handler", n, m))
			continue
		}
		for i, g := range f.MiddlewareGroups[group] {
			drawn[g] = true
			line := "   +- " + g
			if i == 0 {
				line = fmt.Sprintf("%d  +- %s, at the same time:", n, g)
			}
			lines = append(lines, line)
		}
	}
	return lines
}

func signature(f cactus.FunctionDetail) string {
	if f.Raw {
		return f.Name + "(the HTTP request)"
	}
	args := make([]string, len(f.Args))
	for i, a := range f.Args {
		optional := "?"
		if a.Required {
			optional = ""
		}
		args[i] = a.Name + optional + ": " + a.Type
	}
	return f.Name + "(" + strings.Join(args, ", ") + ")"
}

// Style changes how a part of the drawing looks. Both may be nil.
type Style struct {
	// Step paints the lines of the step i.
	Step func(i int, s string) string
	// Note is written at the end of the first line of the step i.
	Note func(i int) string
}

// Draw writes steps as a column of width cells. at tells the line where each step
// begins.
func Draw(steps []Step, width int, style Style) (lines []string, at []int) {
	const label = 14
	width = max(width, 40)
	wire := func(inside bool) string {
		if inside {
			return "|    |"
		}
		return "     |"
	}
	put := func(s string, inside bool) {
		s = ansi.Truncate(s, width-2, "…")
		if inside {
			s += strings.Repeat(" ", max(width-1-ansi.StringWidth(s), 0)) + "|"
		}
		lines = append(lines, s)
	}
	rule := func(title string) {
		s := "+----|"
		if title != "" {
			s += "-- " + title + " "
		}
		lines = append(lines, s+strings.Repeat("-", max(width-1-ansi.StringWidth(s), 0))+"+")
	}
	inside := false
	for i, s := range steps {
		switch {
		case s.Inside && !inside:
			rule("in the instance")
		case !s.Inside && inside:
			rule("")
		case i > 0:
			put(wire(inside), inside)
		}
		inside = s.Inside
		at = append(at, len(lines))
		for n, text := range s.Lines {
			name := ""
			if n == 0 {
				name = s.Name
			}
			left := "  "
			if inside {
				left = "| "
			}
			body := left + fmt.Sprintf("%-*s", label, name) + " " + text
			end := ""
			if n == 0 {
				if s.Else != "" {
					end = "else " + s.Else
				}
				if style.Note != nil {
					if note := style.Note(i); note != "" {
						end = strings.TrimSpace(end + "  " + note)
					}
				}
			}
			if end != "" {
				room := width - 4 - ansi.StringWidth(end)
				body = ansi.Truncate(body, max(room, 0), "…")
				body += strings.Repeat(" ", max(room-ansi.StringWidth(body), 0)+1) + end
			}
			if style.Step != nil { // not the border
				if inside {
					body = "|" + style.Step(i, ansi.Truncate(body[1:], width-3, "…"))
				} else {
					body = style.Step(i, ansi.Truncate(body, width-2, "…"))
				}
			}
			put(body, inside)
		}
	}
	return lines, at
}
