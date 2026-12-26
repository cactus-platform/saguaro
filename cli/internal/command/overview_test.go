package command

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOverview(t *testing.T) {
	fails := map[string]string{} // by path: "status code"
	answers := map[string]any{
		"/me":                      map[string]any{"user": "ada"},
		"/version":                 map[string]any{"version": "2.0.0"},
		"/users":                   []map[string]any{{"name": "ada"}, {"name": "bob"}},
		"/groups":                  []any{},
		"/settings":                []map[string]any{{"key": "a.b", "value": "3", "from": "project"}, {"key": "c.d", "value": "1", "from": "default"}},
		"/repositories/":           []map[string]any{{"id": shopID, "name": "shop", "status": "ready"}},
		"/repositories/" + shopID:  map[string]any{"id": shopID, "name": "shop", "status": "ready"},
		"/bindings/" + shopID:      map[string]any{"provider": "github", "owner": "acme", "name": "shop"},
		"/telemetry/stats":         []map[string]any{{"calls": 7, "errors": 1, "p95_us": 2000}, {"calls": 3, "p95_us": 9000}},
		"/limits/" + shopID:        map[string]any{"default": true},
		"/env/" + shopID + "/prod": map[string]any{"names": []string{"A", "B"}},
		"/repositories/" + shopID + "/environments": []map[string]any{{"name": "prod", "kind": "env", "functions": []map[string]any{{"name": "hello"}}}, {"name": "v1", "kind": "tag"}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/v1")
		if f := fails[path]; f != "" {
			var status int
			var code string
			fmt.Sscan(f, &status, &code)
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"error":{"code":%q}}`, code)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": answers[path]})
	}))
	defer srv.Close()
	run := func(args ...string) (int, string) {
		var out, errs bytes.Buffer
		code := testApp(t, &out, &errs, nil, nil).Run(context.Background(), append([]string{"--api", srv.URL, "overview"}, args...))
		return code, strings.Join(strings.Fields(out.String()), " ")
	}
	has := func(name, out string, wants ...string) {
		t.Helper()
		for _, w := range wants {
			if !strings.Contains(out, w) {
				t.Errorf("%s: %q is missing in %s", name, w, out)
			}
		}
	}

	_, out := run()
	has("platform", out, "Version 2.0.0", "You ada", "Selected none", "Users 2", "Groups 0", "shop ready", "a.b 3")
	if strings.Contains(out, "c.d") {
		t.Error("a default setting is shown")
	}
	_, out = run("shop")
	has("project", out, "Build ready", "Git github:acme/shop", "10 calls, 1 errors, p95 up to 9ms", "Limit the default", "2 variables hello", "v1 tag")

	fails["/users"], fails["/groups"], fails["/version"] = "403 forbidden", "403 forbidden", "404 not_found"
	code, out := run()
	has("no rights", out, "Users not allowed", "does not tell its version", "shop ready")
	fails["/bindings/"+shopID], fails["/telemetry/stats"], fails["/env/"+shopID+"/prod"] = "404 binding_not_found", "503 history_off", "403 forbidden"
	code2, out := run(shopID)
	has("project with problems", out, "Git not bound", "keeps no history", "variables: not allowed", "hello")
	if code != 0 || code2 != 0 {
		t.Errorf("%d %d", code, code2)
	}
	_, out = run("shop", "--json")
	has("json", out, `"problems": {`, `"binding": null`, `"last_hour": null`)

	fails["/repositories/"+shopID] = "404 repository_not_found"
	if code, _ := run(shopID); code != 1 {
		t.Error("an unknown project")
	}
	if code, _ := run("nothing"); code != 1 {
		t.Error("an unknown name")
	}
	fails["/me"] = "401 unauthorized"
	if code, _ := run(); code != 1 {
		t.Error("an invalid token")
	}
	srv.Close()
	if code, _ := run(); code != 1 {
		t.Error("an unreachable platform")
	}
}
