package command

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestTelemetryCommands(t *testing.T) {
	at := "2026-01-02T03:04:05Z"
	var sent string
	answers := map[string]any{
		"/api/v1/repositories/":   []map[string]any{{"id": "p", "name": "shop"}},
		"/api/v1/telemetry/calls": []map[string]any{{"invocation": "i-1", "time": at, "environment": "prod", "function": "hello", "status": 500, "start": "cold", "total_us": 1500, "error_code": "boom"}},
		"/api/v1/telemetry/stats": []map[string]any{{"environment": "prod", "function": "hello", "calls": 7, "p95_us": 2500.4}},
		"/api/v1/telemetry/usage": []map[string]any{{"time": at, "environment": "prod", "function": "hello", "instance": "c1", "cpu_percent": 12.34, "memory": 3 << 20}},
		"/api/v1/telemetry/traces/i-1": []map[string]any{
			{"span": "b", "parent": "a", "name": "handler", "function": "hello", "time": at, "took_us": 900},
			{"span": "a", "parent": "elsewhere", "name": "hello", "function": "hello", "environment": "prod", "time": at, "took_us": 1500}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = r.URL.RawQuery
		_ = json.NewEncoder(w).Encode(map[string]any{"data": answers[r.URL.Path]})
	}))
	defer srv.Close()
	run := func(args string) (int, string) {
		var out bytes.Buffer
		return testApp(t, &out, io.Discard, nil, nil).Run(context.Background(), append([]string{"--api", srv.URL}, strings.Fields(args)...)), out.String()
	}

	for _, c := range []struct {
		args, out, sent string
		code            int
	}{
		{"calls --project p --outcome error --since 2h -n 5", "prod  hello  500  cold  1.5ms  boom", "limit=5&outcome=error&project=p&since=2h", 0},
		{"calls --project shop --outcome odd", "", "", 2},
		{"calls --project p -n 0", "", "", 2},
		{"stats --project p --step 5m", "prod  hello  7", "project=p&step=5m", 0},
		{"usage --project p --env prod", "c1  12.3%  3.0 MiB", "environment=prod&limit=20&project=p", 0},
		{"trace i-1", "  handler ", "", 0},
		{"trace", "", "", 2},
	} {
		sent = ""
		if code, out := run(c.args); code != c.code || !strings.Contains(out, c.out) || sent != c.sent {
			t.Errorf("%s: %d %q sent %q", c.args, code, out, sent)
		}
	}
	if _, out := run("trace i-1"); !strings.HasPrefix(out, "hello in prod") {
		t.Errorf("the call comes before its steps: %s", out)
	}
	for _, args := range []string{"calls --project p", "stats --project p", "usage --project p", "trace i-1"} {
		var v []map[string]any
		if _, out := run(args + " --json"); json.Unmarshal([]byte(out), &v) != nil || len(v) == 0 {
			t.Errorf("%s --json: %s", args, out)
		}
	}
	answers["/api/v1/telemetry/calls"] = nil
	if _, out := run("calls --project p --json"); out != "[]\n" {
		t.Errorf("no calls is an empty list: %q", out)
	}
}

func TestTablesForPeopleAndPrograms(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"data":[{"id":"p-1","name":"shop","status":"ready"}]}`)
	}))
	defer srv.Close()
	run := func(terminal bool, env map[string]string) string {
		var out bytes.Buffer
		a := testApp(t, &out, io.Discard, nil, env)
		a.Terminal = terminal
		a.Run(context.Background(), []string{"--api", srv.URL, "project", "list"})
		return out.String()
	}
	if out := run(false, nil); out != "p-1  shop  ready\n" {
		t.Errorf("%q", out)
	}
	if out := run(true, map[string]string{"TERM": "xterm"}); out != "ID   NAME  STATUS\np-1  shop  \x1b[32mready\x1b[0m\n" {
		t.Errorf("%q", out)
	}
	if out := run(true, map[string]string{"NO_COLOR": "1"}); strings.Contains(out, "\x1b") {
		t.Errorf("%q", out)
	}
}

// Every command can be shown its help, and says what it is for.
func TestHelp(t *testing.T) {
	a := testApp(t, io.Discard, io.Discard, nil, nil)
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		path := strings.Fields(c.CommandPath())[1:]
		var out bytes.Buffer
		if code := testApp(t, &out, io.Discard, nil, nil).Run(context.Background(), append(path, "--help")); code != 0 || c.Short == "" || out.Len() == 0 {
			t.Errorf("%s: %d", c.CommandPath(), code)
		}
		for _, s := range c.Commands() {
			walk(s)
		}
	}
	walk(a.root())
	var out, errb bytes.Buffer
	if code := testApp(t, &out, &errb, nil, nil).Run(context.Background(), []string{"deplo"}); code != 2 || !strings.Contains(errb.String(), "did you mean deploy") {
		t.Errorf("%d %s", code, errb.String())
	}
	if code := testApp(t, &out, &errb, nil, nil).Run(context.Background(), []string{"status", "--nope"}); code != 2 {
		t.Errorf("an unknown option is wrong usage: %d", code)
	}
}
