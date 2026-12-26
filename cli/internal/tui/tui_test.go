package tui

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// update writes the stored screens again: -update, a flag that teatest declares.
func update() bool { return flag.Lookup("update").Value.String() == "true" }

const (
	shop    = "00000000-0000-4000-8000-000000000001"
	billing = "00000000-0000-4000-8000-000000000002"
	secret  = "cact_very_secret"
)

var noon = time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)

// fake is a platform. how changes how it answers: "", empty, failing, denied or
// nohistory.
type fake struct {
	*httptest.Server
	how  string // guarded by mu
	mu   sync.Mutex
	asks []string // method and path
	sent []string // the same with the body, of what changes something
}

func (f *fake) become(mode string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.how = mode
}

func (f *fake) seen(part string) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.asks {
		if strings.Contains(s, part) {
			n++
		}
	}
	return n
}

func (f *fake) changes() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.sent, "\n")
}

type m = map[string]any

func depID(n int) string { return fmt.Sprintf("00000000-0000-4000-9000-%012d", n) }

func deployment(n int, env, status string, ago time.Duration) m {
	return m{"id": depID(n), "number": n, "environment": env, "kind": "env", "source": "upload", "release": fmt.Sprint("r", n%3), "status": status, "commit": strings.Repeat(fmt.Sprint(n%10), 40),
		"by": "ada", "started_at": noon.Add(-ago), "finished_at": noon.Add(-ago + 30*time.Second)}
}

func newFake(t *testing.T, mode string) *fake {
	f := &fake{how: mode}
	f.Server = httptest.NewServer(http.HandlerFunc(f.answer))
	t.Cleanup(f.Close)
	return f
}

func (f *fake) answer(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	q := r.URL.Query()
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	mode := f.how
	f.asks = append(f.asks, r.Method+" "+path)
	if r.Method != "GET" {
		if len(body) > 300 {
			body = []byte("(large)")
		}
		f.sent = append(f.sent, strings.TrimSpace(r.Method+" "+path+" "+string(body)))
	}
	f.mu.Unlock()
	fail := func(status int, code, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(m{"error": m{"code": code, "message": message}})
	}
	reply := func(v any) { _ = json.NewEncoder(w).Encode(m{"data": v}) }
	empty := mode == "empty"
	telemetry := strings.HasPrefix(path, "/telemetry/")
	switch {
	case path == "/me" && mode == "denied":
		reply(m{"user": "eve", "rights": []string{}, "actions": []string{"cactus.v1.project.list", "cactus.v1.project.get"}})
		return
	case path == "/me":
		reply(m{"user": "ada", "rights": []string{"owner"}, "actions": []string{}})
		return
	case path == "/repositories/" || path == "/repositories/"+shop:
	case mode == "failing":
		fail(500, "internal", "Something \x1b[31mbroke")
		return
	case mode == "denied":
		fail(403, "forbidden", "You may not do this")
		return
	case mode == "nohistory" && telemetry:
		fail(503, "history_off", "This platform keeps no history")
		return
	}
	calls := func(function string, n, errs int, p95 float64) m {
		return m{"environment": "prod", "function": function, "calls": n, "errors": errs, "cold": 2, "p50_us": p95 / 2, "p95_us": p95}
	}
	detail := func(name string) m {
		return m{"project": m{"id": shop, "name": "shop"}, "environment": "prod", "name": name, "routes": []string{"GET /" + name + "/{id}"}, "callable": true, "version": "v-" + name + q.Get("environment"),
			"args": []m{{"name": "id", "type": "string", "required": true}, {"name": "expand", "type": "bool"}}, "visibility": []string{"project", "web/*"}, "warm": 2, "isolation": "container",
			"resources": m{"memory": "256Mi", "timeout": "10s"}, "file": "src/" + name + ".py", "line": 12, "auth": "check_token", "middlewares": []string{"log_request", "load_user", "load_cart"},
			"middleware_groups": [][]string{{"load_user", "load_cart"}}}
	}
	envs := []m{
		{"name": "dev", "kind": "env", "stage": 1, "updated_at": noon, "functions": []m{{"name": "orders"}, {"name": "stock"}}, "deployment": deployment(48, "dev", "ready", 5*time.Minute)},
		{"name": "staging", "kind": "env", "stage": 2, "updated_at": noon, "functions": []m{{"name": "orders"}, {"name": "stock"}}, "deployment": deployment(47, "staging", "ready", 2*time.Hour)},
		{"name": "prod", "kind": "env", "stage": 3, "restricted": true, "updated_at": noon, "functions": []m{{"name": "orders"}, {"name": "stock"}, {"name": "users"}, {"name": "web"}}, "deployment": deployment(41, "prod", "ready", 40*time.Minute)},
	}
	switch p := "/repositories/" + shop; {
	case path == "/repositories/" && r.Method == "GET":
		if empty {
			reply([]m{})
			return
		}
		reply([]m{{"id": shop, "name": "shop", "status": "ready"}, {"id": billing, "name": "bil\x1b]0;evil\x07ling", "status": "failed"}})
	case path == p:
		stages := []string{"dev", "staging", "prod"}
		if empty {
			stages = nil
		}
		reply(m{"id": shop, "name": "shop", "status": "ready", "stages": stages})
	case strings.HasSuffix(path, "/environments") && r.Method == "GET":
		if empty || !strings.HasPrefix(path, p) {
			reply([]m{})
			return
		}
		reply(envs)
	case strings.HasPrefix(path, p+"/environments/") && r.Method == "GET":
		for _, e := range envs {
			if strings.HasSuffix(path, "/"+e["name"].(string)) {
				reply(e)
			}
		}
	case strings.HasPrefix(path, p+"/environments/"):
		reply(deployment(49, "prod", "ready", 0))
	case path == p+"/deployments":
		if empty {
			reply([]m{})
			return
		}
		bad := deployment(50, "dev", "failed", time.Minute)
		bad["reason"] = "build orders: exit status 1"
		reply([]m{bad, deployment(48, "dev", "ready", 5*time.Minute), deployment(47, "staging", "ready", 2*time.Hour), deployment(41, "prod", "ready", 40*time.Minute), deployment(40, "prod", "ready", 49*time.Hour)})
	case strings.HasPrefix(path, p+"/deployments/"):
		d := deployment(50, "dev", "failed", time.Minute)
		d["reason"], d["diagnostics"], d["output"] = "build orders: exit status 1", []string{"error [PY001] src/orders.py:3: no name"}, "\x1b[2Jpip install\nno such package\x07\n"
		reply(d)
	case strings.HasPrefix(path, "/env/") && r.Method == "GET":
		switch {
		case empty:
			reply(m{"names": []string{}})
		case strings.HasSuffix(path, "/prod"):
			reply(m{"names": []string{"API_KEY"}})
		default:
			reply(m{"names": []string{"API_KEY", "DB_URL"}})
		}
	case path == "/functions/":
		if empty {
			reply([]m{})
			return
		}
		reply([]m{detail("orders"), detail("stock"), detail("users"), detail("web")})
	case strings.HasPrefix(path, "/functions/"):
		reply(detail(path[strings.LastIndex(path, "/")+1:]))
	case empty && path == "/telemetry/map":
		reply(m{"functions": []m{}, "links": []m{}})
	case empty && telemetry:
		reply([]m{})
	case path == "/telemetry/stats" && q.Get("step") != "":
		var out []m
		for i := range 30 {
			if i > 10 && i < 14 {
				continue // a gap
			}
			s := calls("orders", 100+i*10, i%7, 41000+float64(i)*300)
			s["time"] = noon.Add(-time.Hour + time.Duration(i)*2*time.Minute)
			out = append(out, s)
		}
		reply(out)
	case path == "/telemetry/stats":
		reply([]m{calls("orders", 8100, 16, 41000), calls("stock", 6000, 120, 12000), calls("users", 4100, 0, 9000)})
	case path == "/telemetry/map":
		at := func(name string) m { return m{"project": shop, "environment": "prod", "function": name} }
		reply(m{"functions": []m{calls("web", 8200, 0, 50000), calls("orders", 8100, 16, 41000), calls("stock", 6000, 120, 12000), calls("users", 4100, 0, 9000)},
			"links": []m{{"from": at("web"), "to": at("orders"), "calls": 8100}, {"from": at("orders"), "to": at("stock"), "calls": 6000, "errors": 120, "p95_us": 12000},
				{"from": at("orders"), "to": at("users"), "calls": 90}, {"from": at("web"), "to": at("users"), "calls": 4010}, {"from": at("orders"), "to": m{"hidden": true}, "calls": 3}, {"from": at("users"), "to": at("web"), "calls": 2}}})
	case path == "/telemetry/usage":
		var out []m
		for i := range 40 {
			out = append(out, m{"time": noon.Add(-time.Duration(i) * time.Minute), "instance": fmt.Sprint(i % 2), "cpu_percent": 10 + i%5, "memory": 50 << 20})
		}
		reply(out)
	case path == "/telemetry/calls":
		c := func(id string, status int, start, failed string) m {
			return m{"invocation": id, "trace": "t1", "time": noon.Add(-time.Minute), "project": shop, "environment": "prod", "function": "orders", "method": "GET", "route": "/orders/{id}", "start": start, "failed": failed, "status": status, "total_us": 212000, "handler_us": 180000, "cpu_us": 4000, "memory": 40 << 20}
		}
		reply([]m{c("inv-1", 200, "warm", ""), c("inv-2", 404, "", "access"), c("inv-3", 200, "cache", ""), c("inv-4", 401, "warm", ""), c("inv-5", 504, "warm", "")})
	case strings.HasPrefix(path, "/telemetry/traces/"):
		span := func(id, parent, name string, at, took int) m {
			return m{"trace": "t1", "span": id, "parent": parent, "invocation": "inv-1", "function": "orders", "name": name, "time": noon.Add(time.Duration(at) * time.Millisecond), "took_us": took * 1000}
		}
		stock := span("b", "a", "stock", 40, 74)
		stock["function"], stock["invocation"], stock["error"] = "stock", "inv-9", "KeyError: \x1b[31m'id'"
		reply([]m{span("a", "", "orders", 0, 212), span("", "a", "resolve", 0, 2), span("", "a", "access", 2, 2), span("", "a", "handler", 10, 180), stock})
	case strings.HasPrefix(path, "/telemetry/xray/"):
		reply(m{"invocation": "inv-1", "function": "orders", "environment": "prod", "status": 500, "total_us": 212000, "decision": "owner", "steps": []m{{"stage": "access", "at_us": 10, "took_us": 2000}}, "error": "KeyError", "logs": []m{{"time": noon, "function": "orders", "message": "saved 41"}}, "code": m{"module": "orders"}})
	case path == "/stack":
		reply(m{"version": "abc", "services": []m{{"name": "api", "state": "ok", "took_ms": 0.1, "needed_for": "everything"}, {"name": "database", "state": "ok", "took_ms": 1.2, "needed_for": "everything"}, {"name": "registry", "state": "down", "needed_for": "deployments"}, {"name": "history", "state": "not_set_up", "needed_for": "graphs"}}})
	case path == "/logs":
		w.Header().Set("Content-Type", "text/event-stream")
		if !empty {
			for i, s := range []string{"saved 41", "\x1b[2J\x1b]0;evil\x07wiped", "failed: no stock"} {
				b, _ := json.Marshal(m{"seq": i + 1, "time": noon, "project": shop, "environment": "prod", "function": "orders", "invocation": "inv-1", "level": []string{"info", "", "error"}[i], "message": s})
				fmt.Fprintf(w, "data: %s\n\n", b)
			}
		}
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	case path == "/users" && r.Method == "GET":
		reply([]m{{"name": "ada", "email": "ada@example.com"}, {"name": "bob", "disabled_at": noon}})
	case path == "/groups":
		reply([]m{{"name": "web", "members": []string{"ada", "bob"}}})
	case path == "/roles":
		reply([]m{{"id": "1", "user": "ada", "role": "owner"}, {"id": "2", "group": "web", "role": "viewer", "on": "shop"}})
	case path == "/tokens/" && r.Method == "GET":
		reply([]m{{"id": "9", "name": "ci", "prefix": "cact_ab", "scopes": []string{"deploy"}}})
	case path == "/me/tokens" && r.Method == "POST":
		reply(m{"id": "10", "name": "token", "token": "cact_shown_once"})
	case path == "/me/tokens":
		reply([]m{{"id": "8", "name": "laptop", "prefix": "cact_cd"}})
	case path == "/settings":
		reply([]m{{"key": "deploy.timeout", "value": "10m", "from": "default", "about": "How long a build may take"}, {"key": "telemetry.calls_keep", "value": "168h", "from": "platform", "max": "720h", "about": "How long calls are kept"}})
	case strings.HasPrefix(path, "/bindings/"):
		if empty {
			fail(404, "not_found", "No binding")
			return
		}
		reply(m{"provider": "github", "owner": "acme", "name": "shop"})
	case strings.HasPrefix(path, "/limits/"):
		reply(m{"project": "shop", "allow": []string{"function.invoke@*"}, "default": true})
	default:
		reply(m{})
	}
}

// driver runs an app without a terminal, one message after the other.
type driver struct {
	t *testing.T
	*app
	msgs chan tea.Msg
}

func init() { time.Local = time.UTC } // the screens show local times

func drive(t *testing.T, f *fake, w, h int, change ...func(*Options)) *driver {
	home := t.TempDir()
	o := Options{Client: &cactus.Client{BaseURL: f.URL, Token: secret}, Platform: "staging-eu", Dir: t.TempDir(), Mouse: true,
		Getenv: func(k string) string {
			return map[string]string{"HOME": home, "XDG_CONFIG_HOME": home, "USERPROFILE": home, "AppData": home}[k]
		}}
	for _, c := range change {
		c(&o)
	}
	a := newApp(context.Background(), o)
	a.now = func() time.Time { return noon }
	a.after = func(time.Duration, tea.Msg) tea.Cmd { return nil } // nothing asks again by itself
	d := &driver{t, a, make(chan tea.Msg, 1000)}
	t.Cleanup(func() { a.close() })
	d.send(tea.WindowSizeMsg{Width: w, Height: h})
	d.run(a.Init())
	d.settle()
	return d
}

func (d *driver) run(c tea.Cmd) {
	if c != nil {
		go func() { d.msgs <- c() }()
	}
}

func (d *driver) send(msg tea.Msg) {
	switch msg := msg.(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			d.run(c)
		}
	default:
		_, c := d.Update(msg)
		d.run(c)
	}
}

// settle handles what comes until it is quiet.
func (d *driver) settle() {
	for {
		select {
		case msg := <-d.msgs:
			if strings.Contains(fmt.Sprintf("%T", msg), "link") { // the cursor
				continue
			}
			d.send(msg)
		case <-time.After(150 * time.Millisecond):
			return
		}
	}
}

func press(k string) tea.KeyPressMsg {
	for name, code := range map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "tab": tea.KeyTab, "up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight, "backspace": tea.KeyBackspace} {
		if k == name {
			return tea.KeyPressMsg{Code: code}
		}
	}
	if k == "space" {
		k = " "
	}
	return tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
}

func (d *driver) keys(ks ...string) *driver {
	for _, k := range ks {
		d.send(press(k))
		d.settle()
	}
	return d
}

func (d *driver) write(s string) *driver {
	for _, r := range s {
		d.send(press(string(r)))
	}
	d.settle()
	return d
}

func (d *driver) shot() string {
	raw := d.View().Content
	if strings.Contains(raw, "\x1b[2J") || strings.Contains(raw, "\x1b]0;") || strings.Contains(raw, "\x07") {
		d.t.Error("what others wrote controls the terminal")
	}
	s := ansi.Strip(raw)
	if strings.Contains(s, secret) {
		d.t.Error("the token is on the screen")
	}
	lines := strings.Split(s, "\n")
	for i := range lines {
		if n := ansi.StringWidth(lines[i]); n > d.w {
			d.t.Errorf("line %d has %d cells of %d: %s", i, n, d.w, lines[i])
		}
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	if len(lines) > d.h {
		d.t.Errorf("%d lines of %d", len(lines), d.h)
	}
	return strings.Join(lines, "\n") + "\n"
}

func (d *driver) has(parts ...string) {
	d.t.Helper()
	s := d.shot()
	for _, p := range parts {
		if !strings.Contains(s, p) {
			d.t.Errorf("%q is missing in\n%s", p, s)
		}
	}
}

// same compares the screen with the stored one.
func (d *driver) same(name string) {
	d.t.Helper()
	path := filepath.Join("testdata", name+".txt")
	got := d.shot()
	if update() {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			d.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			d.t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		d.t.Fatal(err)
	}
	if w := strings.ReplaceAll(string(want), "\r\n", "\n"); w != got {
		d.t.Errorf("%s is another screen; go test ./internal/tui -update writes it again. got:\n%s\nwant:\n%s", name, got, w)
	}
}

var sizes = [][2]int{{80, 24}, {140, 40}}

func onProject(o *Options)  { o.Project = shop }
func onPlatform(o *Options) { o.OnPlatform = true }

func TestScreens(t *testing.T) {
	platform := []string{"dashboard", "projects", "stack", "access", "settings"}
	project := []string{"dashboard", "functions", "stages", "deployments", "map", "metrics", "logs", "settings"}
	for _, size := range sizes {
		for _, mode := range []string{"", "empty", "failing", "denied", "nohistory"} {
			for _, level := range []struct {
				name string
				tabs []string
				go_  func(*Options)
			}{{"platform", platform, onPlatform}, {"project", project, onProject}} {
				t.Run(fmt.Sprint(size[0], mode, level.name), func(t *testing.T) {
					t.Parallel()
					d := drive(t, newFake(t, mode), size[0], size[1], level.go_)
					for i, tab := range level.tabs {
						if i > 0 {
							d.send(press(fmt.Sprint(i + 1)))
							d.settle()
						}
						d.same(strings.Trim(fmt.Sprintf("%s-%s-%d-%s", level.name, tab, size[0], mode), "-"))
					}
				})
			}
		}
	}
}
