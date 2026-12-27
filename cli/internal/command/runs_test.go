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
)

func TestRunsCommand(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		path := strings.TrimPrefix(r.URL.String(), "/api/v1/runs/"+shopID)
		asked = append(asked, strings.TrimSpace(r.Method+" "+path+" "+string(b)))
		run := map[string]any{"id": id(1), "environment": "prod", "kind": "queue", "queue": "mail", "function": "send", "state": "failed", "attempts": 2,
			"created_at": "2026-01-02T03:04:05Z", "error_code": "handler_error", "error": "no \x1b[2Jpost"}
		var data any = run
		switch {
		case strings.HasSuffix(path, "/cancel"):
			w.WriteHeader(409)
			_, _ = w.Write([]byte(`{"error":{"code":"run_over","message":"the run is over"}}`))
			return
		case strings.HasPrefix(path, "?"):
			data = []any{run}
		case r.Method == "POST":
			w.WriteHeader(202)
			data = map[string]any{"id": id(2)}
		default:
			run["input"] = map[string]any{"to": "ada"}
			run["steps"] = []any{map[string]any{"name": "approval", "kind": "wait", "event": "ok", "state": "running", "started_at": "2026-01-02T03:04:05Z", "until": "2026-01-05T03:04:05Z"}}
			run["history"] = []any{map[string]any{"number": 2, "started_at": "2026-01-02T03:04:05Z", "finished_at": "2026-01-02T03:04:06Z", "outcome": "failed", "invocation": "inv-2", "error_code": "handler_error"}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()
	t.Chdir(t.TempDir())
	for _, c := range []struct {
		args string
		code int
		has  string // in what it prints
		asks string
	}{
		{"runs --env prod --state failed --function Mail::send -n 5", 0, "queue mail  failed  2", "GET ?environment=prod&function=Mail.send&limit=5&state=failed"},
		{"runs --state odd", 2, "--state is one of", ""},
		{"runs nothing", 2, "unknown command", ""},
		{"runs show " + id(1), 0, `{"to":"ada"}`, "GET /" + id(1)},
		{"runs show " + id(1), 0, "inv-2", "GET /" + id(1)},
		{"runs show " + id(1), 0, "wait for ok until", "GET /" + id(1)},
		{"runs send " + id(1) + ` approval --data {"by":1}`, 0, "sent", "POST /" + id(1) + `/events/approval {"by":1}`},
		{"runs send " + id(1) + " approval", 0, "sent", "POST /" + id(1) + "/events/approval null"},
		{"runs send " + id(1) + " approval --data {", 2, "", ""},
		{"runs show 5", 2, "not the id of a run", ""},
		{"runs restart " + id(1), 0, id(2), "POST /" + id(1) + "/restart"},
		{"runs cancel " + id(1), 1, "the run is over", "POST /" + id(1) + "/cancel"},
		{`runs start Mail::send --data {"a":1} --delay 10m`, 0, id(2), `POST  {"delay":"10m0s","environment":"prod","function":"Mail.send","input":{"a":1}}`},
		{"runs start send --data [1]", 2, "JSON object", ""},
		{"runs start send --data null", 2, "JSON object", ""},
	} {
		asked = nil
		var out bytes.Buffer
		a := testApp(t, &out, &out, strings.NewReader(""), map[string]string{})
		code := a.Run(context.Background(), append([]string{"--api", srv.URL}, append(strings.Fields(c.args), "--project", shopID)...))
		if code != c.code || !strings.Contains(out.String(), c.has) || strings.Join(asked, "|") != c.asks {
			t.Errorf("%s: %d %q asked %q", c.args, code, out.String(), asked)
		}
		if strings.Contains(out.String(), "\x1b[2J") {
			t.Errorf("%s: an escape code of a function reached the terminal", c.args)
		}
	}
}
