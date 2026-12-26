package cactus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDeployments(t *testing.T) {
	var asked []string
	var form map[string][]string
	polls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.Method + " " + strings.TrimPrefix(r.URL.String(), "/api/v1")
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			_ = r.ParseMultipartForm(1 << 20)
			form = r.MultipartForm.Value
			fmt.Fprint(w, wrap(map[string]any{"status": "pending", "deployment": "d-2", "repository": map[string]any{"id": "p"}}))
			return
		}
		body, _ := io.ReadAll(r.Body)
		asked = append(asked, strings.TrimSpace(path+" "+string(body)))
		switch {
		case strings.HasSuffix(path, "/deployments/d-2"):
			status := "building"
			if polls++; polls > 2 {
				status = "failed"
			}
			fmt.Fprint(w, wrap(map[string]any{"id": "d-2", "status": status, "reason": "why", "output": "text"}))
		case strings.Contains(path, "/deployments"):
			fmt.Fprint(w, wrap([]any{map[string]any{"number": 7}}))
		case strings.HasSuffix(path, "/promote"):
			w.WriteHeader(409)
			fmt.Fprint(w, `{"error":{"code":"source_changed","message":"look again"}}`)
		case strings.HasSuffix(path, "/stack"):
			w.WriteHeader(403)
			fmt.Fprint(w, `{"error":{"code":"forbidden"}}`)
		default:
			fmt.Fprint(w, wrap(map[string]any{"number": 9}))
		}
	}))
	defer srv.Close()
	c, ctx := &Client{BaseURL: srv.URL}, context.Background()

	up, err := c.Deploy(ctx, Source{Project: "p", Name: "x", Environment: "dev", Commit: "abc", Ref: "main", Dirty: true}, strings.NewReader("zip"))
	if err != nil || up.Deployment != "d-2" || up.Project.ID != "p" || up.Project.Status != "pending" {
		t.Fatalf("%+v %v", up, err)
	}
	if got, _ := json.Marshal(form); string(got) != `{"platform.cactus.deployment.commit":["abc"],"platform.cactus.deployment.dirty":["true"],"platform.cactus.deployment.environment":["dev"],"platform.cactus.deployment.ref":["main"],"platform.cactus.repository.id":["p"]}` {
		t.Errorf("%s", got)
	}
	var seen []string
	d, err := c.WaitDeployment(ctx, "p", "d-2", time.Millisecond, func(s string) { seen = append(seen, s) })
	if err != nil || d.Status != "failed" || d.Reason != "why" || d.Output != "text" || strings.Join(seen, ",") != "building,failed" {
		t.Errorf("%+v %v %v", d, err, seen)
	}

	asked = nil
	if list, err := c.Deployments(ctx, "p", "prod", 5, 8); err != nil || list[0].Number != 7 {
		t.Error(list, err)
	}
	_, _ = c.Deployments(ctx, "p", "", 0, 0)
	if d, err := c.Rollback(ctx, "p", "prod", "d-1"); err != nil || d.Number != 9 {
		t.Error(d, err)
	}
	_, _ = c.Rollback(ctx, "p", "a/b", "")
	var api *APIError
	if _, err := c.Promote(ctx, "p", "prod", "dev", "d-1"); !errors.As(err, &api) || api.Code != "source_changed" || api.NoRoute() {
		t.Error(err)
	}
	if has, err := c.HasDeployments(ctx); !has || err != nil {
		t.Error("a refusal means that it is there", err)
	}
	want := []string{
		"GET /repositories/p/deployments?before=8&environment=prod&limit=5", "GET /repositories/p/deployments",
		`POST /repositories/p/environments/prod/rollback {"deployment":"d-1"}`, "POST /repositories/p/environments/a%2Fb/rollback {}",
		`POST /repositories/p/environments/prod/promote {"deployment":"d-1","from":"dev"}`, "GET /stack",
	}
	if strings.Join(asked, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s", strings.Join(asked, "\n"))
	}
}

func TestOlderPlatforms(t *testing.T) {
	status := 404
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		if status == 404 {
			fmt.Fprint(w, "404 page not found")
		}
	}))
	defer srv.Close()
	c, ctx := &Client{BaseURL: srv.URL}, context.Background()
	if has, err := c.HasDeployments(ctx); has || err != nil {
		t.Errorf("%v %v", has, err)
	}
	status = 405
	var api *APIError
	if _, err := c.Unbind(ctx, "p"); !errors.As(err, &api) || !api.NoRoute() {
		t.Errorf("%v", err)
	}
	status = 502
	if _, err := c.HasDeployments(ctx); err == nil {
		t.Error("it is not known")
	}
}

func TestFunctionAndMap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.String(), "/api/v1") {
		case "/functions/p/a%2Fb/hello":
			fmt.Fprint(w, wrap(map[string]any{"name": "hello", "middlewares": []string{}, "resources": map[string]any{"memory": "1Gi"}}))
		case "/functions/?details=true&environment=dev&project=p":
			fmt.Fprint(w, wrap([]any{map[string]any{"name": "hello"}}))
		case "/telemetry/map?environment=dev&project=p&since=1h":
			fmt.Fprint(w, wrap(map[string]any{"links": []any{map[string]any{"from": map[string]any{"hidden": true}, "to": map[string]any{"function": "hello"}, "calls": 3}}}))
		default:
			t.Errorf("asked for %s", r.URL)
		}
	}))
	defer srv.Close()
	c, ctx := &Client{BaseURL: srv.URL}, context.Background()
	if f, err := c.Function(ctx, "p", "a/b", "hello"); err != nil || !f.Known() || f.Resources.Memory != "1Gi" {
		t.Errorf("%+v %v", f, err)
	}
	if l, err := c.Functions(ctx, "p", "dev", true); err != nil || len(l) != 1 || l[0].Known() {
		t.Errorf("%+v %v", l, err)
	}
	if m, err := c.Map(ctx, Past{Project: "p", Environment: "dev", Since: "1h", Function: "x"}); err != nil || !m.Links[0].From.Hidden || m.Links[0].Calls != 3 {
		t.Errorf("%+v %v", m, err)
	}
}
