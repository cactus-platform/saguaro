package command

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/cactus-platform/saguaro/cli/internal/ops"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// staged is a platform with dev, staging and prod, that records deployments.
type staged struct {
	url    string
	old    bool // it knows none of the new routes
	status string
	posts  []string
	form   map[string][]string
}

func id(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

func newStaged(t *testing.T) *staged {
	s := &staged{status: "ready"}
	dep := func(n int, env, release, status string) map[string]any {
		return map[string]any{"id": id(n), "number": n, "environment": env, "kind": "env", "source": "upload", "release": release, "status": status,
			"commit": strings.Repeat(fmt.Sprint(n), 40), "by": "ada", "started_at": "2026-01-02T03:04:05Z", "finished_at": "2026-01-02T03:04:35Z"}
	}
	all := []map[string]any{dep(5, "prod", "r3", "failed"), dep(4, "prod", "r2", "ready"), dep(3, "staging", "r3", "ready"), dep(2, "prod", "r2", "ready"), dep(1, "prod", "r1", "ready")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/v1")
		env := func(name string, stage int, d map[string]any) map[string]any {
			e := map[string]any{"name": name, "kind": "env", "stage": stage, "deployment": d}
			if s.old {
				delete(e, "deployment")
			}
			return e
		}
		fresh := strings.Contains(path, "/deployments") || strings.HasSuffix(path, "/missing-files") || strings.HasSuffix(path, "/promote") || strings.HasSuffix(path, "/rollback") || path == "/stack" || r.Method == "DELETE"
		var data any
		switch p := "/repositories/" + shopID; {
		case s.old && fresh:
			http.NotFound(w, r)
			return
		case r.Method == "POST" && path == "/repositories/":
			_ = r.ParseMultipartForm(1 << 20)
			s.form = r.MultipartForm.Value
			data = map[string]any{"status": "pending", "deployment": id(5), "repository": map[string]any{"id": shopID}}
			if s.old {
				delete(data.(map[string]any), "deployment")
			}
		case r.Method == "POST":
			b, _ := io.ReadAll(r.Body)
			s.posts = append(s.posts, strings.TrimSpace(strings.TrimPrefix(path, p)+" "+string(b)))
			data = dep(6, "prod", "r1", "ready")
		case path == p:
			data = map[string]any{"id": shopID, "name": "shop", "status": "ready", "stages": []string{"dev", "staging", "prod"}}
			if s.old {
				delete(data.(map[string]any), "stages")
			}
		case path == p+"/environments":
			data = []any{env("staging", 2, all[2]), env("prod", 3, all[1])}
		case path == p+"/environments/prod":
			data = env("prod", 3, all[1])
		case path == p+"/environments/staging":
			data = env("staging", 2, all[2])
		case path == p+"/deployments":
			var list []any
			before := r.URL.Query().Get("before")
			for _, d := range all {
				if e := r.URL.Query().Get("environment"); (e == "" || e == d["environment"]) && (before == "" || fmt.Sprint(d["number"]) < before) {
					list = append(list, d)
				}
			}
			data = list
		case strings.HasPrefix(path, p+"/deployments/"):
			d := all[0]
			for _, x := range all {
				if strings.HasSuffix(path, x["id"].(string)) {
					d = x
				}
			}
			d = map[string]any{"id": d["id"], "number": d["number"], "environment": "prod", "status": s.status, "started_at": d["started_at"], "diagnostics": []string{"error [PY001] app.py:3"}}
			if s.status == "failed" {
				d["reason"], d["output"] = "build hello: exit status 1", "\x1b[2Jpip says no\x07\n"
			}
			data = d
		case path == "/bindings/"+shopID:
			data = map[string]any{"provider": "github", "owner": "acme", "name": "shop"}
		case path == "/stack":
			data = map[string]any{"services": []any{map[string]any{"name": "database", "state": "ok", "took_ms": 1.2}, map[string]any{"name": "registry", "state": "down", "needed_for": "deployments"}, map[string]any{"name": "history", "state": "not_set_up"}}}
		case strings.HasPrefix(path, "/functions/"):
			f := map[string]any{"name": "orders", "routes": []string{"GET /orders"}, "middlewares": []string{"log"}, "visibility": []string{"public"}}
			data = f
			if path == "/functions/" {
				data = []any{f}
			}
			if s.old {
				delete(f, "middlewares")
			}
		case path == "/telemetry/map":
			from := map[string]any{"project": shopID, "environment": "prod", "function": "orders"}
			data = map[string]any{"links": []any{map[string]any{"from": from, "to": map[string]any{"project": shopID, "environment": "prod", "function": "stock"}}, map[string]any{"from": from, "to": map[string]any{"hidden": true}}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	t.Chdir(t.TempDir())
	if err := ops.WriteProject(".", shopID); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *staged) run(t *testing.T, in string, terminal bool, args ...string) (int, string, string) {
	var out, errs bytes.Buffer
	a := testApp(t, &out, &errs, strings.NewReader(in), map[string]string{"NO_COLOR": "1"})
	a.Terminal = terminal
	code := a.Run(context.Background(), append([]string{"--api", s.url}, args...))
	return code, out.String(), errs.String()
}

func TestDeploymentsCommand(t *testing.T) {
	s := newStaged(t)
	code, out, _ := s.run(t, "", false, "deployments", "--env", "prod")
	if code != 0 || strings.Count(out, "\n") != 4 || !strings.HasPrefix(out, "#5  prod  failed  upload  5555555  ada") || !strings.Contains(out, "30s") {
		t.Errorf("%d %s", code, out)
	}
	s.status = "failed"
	for _, ref := range []string{"5", "#5", id(5)} {
		code, out, _ = s.run(t, "", false, "deployments", "show", ref)
		if code != 0 || !strings.Contains(out, "exit status 1") || !strings.Contains(out, "  pip says no") || strings.ContainsAny(out, "\x1b\x07") {
			t.Errorf("%s: %d %q", ref, code, out)
		}
	}
	if code, _, errs := s.run(t, "", false, "deployments", "show", "99"); code != 1 || !strings.Contains(errs, "no deployment #99") {
		t.Errorf("%d %s", code, errs)
	}
	if code, _, _ := s.run(t, "", false, "deployments", "show", "x"); code != 2 {
		t.Error("x is not a number")
	}
	if code, _, _ := s.run(t, "", false, "deployments", "nothing"); code != 2 {
		t.Error("an unknown command")
	}
}

func TestRollbackAndPromoteCommands(t *testing.T) {
	s := newStaged(t)
	// 5 failed, and 4 and 2 are the live release: 1 is the earlier one.
	if code, _, errs := s.run(t, "no\n", false, "rollback"); code != 1 || len(s.posts) != 0 || !strings.Contains(errs, "#1 (1111111)") || !strings.Contains(errs, "#4 (4444444)") {
		t.Errorf("%d %v %s", code, s.posts, errs)
	}
	if code, out, errs := s.run(t, "prod\n", false, "rollback"); code != 0 || out != "prod serves #1 (1111111) again, as deployment #6\n" {
		t.Errorf("%d %s %s", code, out, errs)
	}
	s.run(t, "", false, "rollback", "2", "--yes")
	if got := strings.Join(s.posts, "\n"); got != `/environments/prod/rollback {"deployment":"`+id(1)+`"}`+"\n"+`/environments/prod/rollback {"deployment":"`+id(2)+`"}` {
		t.Error(got)
	}
	if code, _, errs := s.run(t, "", false, "rollback", "--env", "staging", "--yes"); code != 1 || !strings.Contains(errs, "no earlier deployment") {
		t.Errorf("%d %s", code, errs)
	}

	s.posts = nil
	if code, out, errs := s.run(t, "prod\n", false, "promote", "staging"); code != 0 || !strings.Contains(errs, "prod serve #3 (3333333)") || !strings.Contains(errs, "serves #4") || !strings.Contains(out, "prod serves #3") {
		t.Errorf("%d %s %s", code, out, errs)
	}
	if got := strings.Join(s.posts, "\n"); got != `/environments/prod/promote {"deployment":"`+id(3)+`","from":"staging"}` {
		t.Error(got)
	}
	if code, _, errs := s.run(t, "", false, "promote", "prod", "--yes"); code != 1 || !strings.Contains(errs, "last stage") {
		t.Errorf("%d %s", code, errs)
	}
}

func TestDeployFollowsItsOwnDeployment(t *testing.T) {
	s := newStaged(t)
	os.WriteFile("app.py", []byte("x"), 0o644)
	if code, out, errs := s.run(t, "", false, "deploy", "--env", "dev"); code != 0 || !strings.Contains(out, "status: ready") || s.form["platform.cactus.deployment.environment"][0] != "dev" {
		t.Errorf("%d %s %s", code, out, errs)
	}
	if _, rebuilt := s.form["platform.cactus.deployment.rebuild"]; rebuilt {
		t.Error("rebuilt without being asked")
	}
	if code, _, errs := s.run(t, "", false, "deploy", "--rebuild"); code != 0 || s.form["platform.cactus.deployment.rebuild"][0] != "true" {
		t.Errorf("%d %s %v", code, errs, s.form)
	}
	s.status = "failed"
	code, _, errs := s.run(t, "", false, "deploy")
	if code != 1 || !strings.Contains(errs, "pip says no") || !strings.Contains(errs, "[PY001]") || !strings.Contains(errs, "deployment #5 failed: build hello") || strings.Contains(errs, "\x1b") {
		t.Errorf("%d %q", code, errs)
	}
}

func TestLiveCommit(t *testing.T) {
	s := newStaged(t)
	if _, out, _ := s.run(t, "", true, "status"); !strings.Contains(out, "\nLive\n") || !strings.Contains(out, "prod     #4 (4444444)") {
		t.Error(out)
	}
	if _, out, _ := s.run(t, "", false, "status"); out != shopID+"  shop  ready\n" {
		t.Errorf("the output for programs changed: %q", out)
	}
	if _, out, _ := s.run(t, "", false, "overview", shopID); !strings.Contains(out, "Last deployments\n  #5") || !strings.Contains(out, "#4 (4444444)") {
		t.Error(out)
	}
}

func TestStackFunctionAndUnbind(t *testing.T) {
	s := newStaged(t)
	if code, out, errs := s.run(t, "", false, "stack"); code != 1 || !strings.Contains(out, "history   not set up  -") || !strings.Contains(errs, "not working: registry") {
		t.Errorf("%d %s %s", code, out, errs)
	}
	if code, out, _ := s.run(t, "", false, "function", "show", "orders"); code != 0 || !strings.Contains(out, "called: stock, another project") || !strings.Contains(out, "anyone may call this") || !strings.Contains(out, "1  log, wraps") {
		t.Errorf("%d %s", code, out)
	}
	if code, out, _ := s.run(t, "", false, "function", "list"); code != 0 || out != "orders  GET /orders\n" {
		t.Errorf("%d %q", code, out)
	}
	if code, out, _ := s.run(t, "acme/shop\n", false, "unbind"); code != 0 || !strings.Contains(out, "no longer bound") {
		t.Errorf("%d %s", code, out)
	}
	if code, _, _ := s.run(t, "\n", false, "unbind"); code != 1 {
		t.Error("it must ask")
	}
}

func TestAnOlderPlatform(t *testing.T) {
	s := newStaged(t)
	s.old = true
	os.WriteFile("app.py", []byte("x"), 0o644)
	if code, out, errs := s.run(t, "", false, "deploy"); code != 0 || !strings.Contains(out, "status: ready") {
		t.Errorf("deploy must work: %d %s %s", code, out, errs)
	}
	s.form = nil
	if code, _, errs := s.run(t, "", false, "deploy", "--env", "dev"); code != 1 || s.form != nil || !strings.Contains(errs, "must be upgraded") {
		t.Errorf("it would have gone to prod: %d %v %s", code, s.form, errs)
	}
	for _, args := range []string{"deployments", "deployments show 3", "rollback --yes", "promote staging --yes", "stack", "unbind --yes"} {
		if code, _, errs := s.run(t, "", false, strings.Fields(args)...); code != 1 || !strings.Contains(errs, "must be upgraded") {
			t.Errorf("%s: %d %s", args, code, errs)
		}
	}
	if code, out, errs := s.run(t, "", false, "function", "show", "orders"); code != 0 || strings.Contains(out, "MIDDLEWARES") || !strings.Contains(errs, "must be upgraded") {
		t.Errorf("%d %s %s", code, out, errs)
	}
	if code, out, _ := s.run(t, "", false, "overview", shopID); code != 0 || !strings.Contains(out, "Last deployments\n  the platform must be upgraded") {
		t.Errorf("%d %s", code, out)
	}
	if _, out, _ := s.run(t, "", true, "status"); !strings.Contains(out, "commit not known") {
		t.Error(out)
	}
}
