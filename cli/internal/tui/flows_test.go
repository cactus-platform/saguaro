package tui

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/cactus-platform/saguaro/cli/internal/selection"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

func TestStart(t *testing.T) {
	t.Parallel()
	f := newFake(t, "")
	d := drive(t, f, 80, 24, func(o *Options) {
		os.WriteFile(filepath.Join(o.Dir, ".cactus-project"), []byte(shop), 0o644)
		if err := selection.Save(o.Getenv, f.URL, selection.Selection{ID: shop, Name: "shop", Environment: "staging"}); err != nil {
			t.Fatal(err)
		}
		if err := selection.Leave(o.Getenv, f.URL, selection.Place{Selection: selection.Selection{ID: billing}, Tab: "Logs"}); err != nil {
			t.Fatal(err)
		}
	})
	d.same("start-80")
	d.keys("down", "enter")
	d.has("shop > staging", "[Dashboard]")
	d.keys("5")
	d.keys("q")
	left, _, _ := selection.Left(d.opt.Getenv, f.URL)
	if left.ID != shop || left.Environment != "staging" || left.Tab != "Map" {
		t.Errorf("%+v", left)
	}
	if s, _, _ := selection.Load(d.opt.Getenv, f.URL); s.Environment != "staging" || s.ID != shop {
		t.Errorf("the selection changed: %+v", s)
	}
	drive(t, newFake(t, "empty"), 140, 40).same("start-140-empty")
}

func TestStartFails(t *testing.T) {
	t.Parallel()
	f := newFake(t, "")
	f.Close()
	d := drive(t, f, 80, 24)
	d.has("! ")
}

func TestFunctionLevel(t *testing.T) {
	t.Parallel()
	for _, size := range sizes {
		d := drive(t, newFake(t, ""), size[0], size[1], onProject)
		wide := map[bool]string{true: "140", false: "80"}[size[0] == 140]
		d.keys("2", "enter")
		d.same("function-flow-" + wide)
		d.keys("e", "enter")
		d.has("compared with dev")
		d.keys("esc", "t")
		d.has("Which call?")
		d.keys("down", "enter")
		d.same("function-flow-refused-" + wide)
		d.keys("esc", "2")
		d.same("function-calls-" + wide)
		d.keys("enter")
		d.same("trace-" + wide)
		d.keys("x")
		d.has("KeyError", "saved 41")
		d.keys("esc", "4")
		d.has("orders, last 1h")
		d.keys("5")
		d.has("load_user")
		d.keys("esc")
		d.has("[Functions]")
	}
}

// Where a call ended is told on the step that ended it.
func TestOverlay(t *testing.T) {
	t.Parallel()
	d := drive(t, newFake(t, ""), 140, 40, onProject)
	d.keys("2", "enter")
	p := d.page().(*flowPage)
	for _, c := range []struct {
		call cactus.Call
		want string
	}{
		{cactus.Call{Status: 200}, ""},
		{cactus.Call{Status: 200, Start: "cache"}, "CACHE"},
		{cactus.Call{Status: 404, Failed: "access"}, "ACCESS"},
		{cactus.Call{Status: 401}, "AUTH"},
		{cactus.Call{Status: 502, Failed: "create"}, "INSTANCE"},
		{cactus.Call{Status: 504}, "HANDLER"},
		{cactus.Call{Status: 500}, "HANDLER"},
	} {
		if p.lay(c.call, nil); p.ended != c.want {
			t.Errorf("%+v ended at %q", c.call, p.ended)
		}
		d.shot()
	}
}

func TestPromote(t *testing.T) {
	t.Parallel()
	f := newFake(t, "")
	d := drive(t, f, 80, 24, onProject)
	d.keys("3", "p")
	d.has("prod is the last stage")
	d.keys("left", "p")
	d.same("promote-80")
	d.write("staging").keys("enter")
	if f.changes() != "" {
		t.Error("the wrong name was accepted")
	}
	d.has("this is not the name")
	d.keys(strings.Split(strings.Repeat("backspace ", 7)+"p r o d enter", " ")...)
	if want := `POST /repositories/` + shop + `/environments/prod/promote {"deployment":"` + depID(47) + `","from":"staging"}`; f.changes() != want {
		t.Error(f.changes())
	}
	d.has("prod serves #47 (7777777), as deployment #49")
}

func TestRollbackAndDeployment(t *testing.T) {
	t.Parallel()
	f := newFake(t, "")
	d := drive(t, f, 80, 24, onProject)
	d.keys("4", "b")
	d.has("only what was deployed can be served again")
	d.keys("enter")
	d.same("deployment-80")
	d.keys("esc", "end", "b")
	d.has("Type prod to confirm", "cactus rollback 40 --env prod --project shop")
	d.write("prod").keys("enter")
	if !strings.HasSuffix(f.changes(), `/environments/prod/rollback {"deployment":"`+depID(40)+`"}`) {
		t.Error(f.changes())
	}
	d.keys("4", "home")
	for range 9 { // to what prod serves
		if strings.Contains(d.shot(), "> #41 ") {
			break
		}
		d.keys("down")
	}
	d.keys("b")
	d.has("prod serves #41 (1111111) already")
	d.keys("3", "b")
	d.has("Roll back prod")
	d.keys("esc")
	d.has("nothing was changed")
}

func TestRetire(t *testing.T) {
	t.Parallel()
	f := newFake(t, "")
	d := drive(t, f, 80, 24, onProject)
	d.keys("3", "x", "enter")
	d.write("dev").keys("enter")
	d.has("this is not the name")
	if f.changes() != "" {
		t.Error(f.changes())
	}
	d.keys("backspace", "backspace", "backspace")
	d.write("prod").keys("enter")
	if c := f.changes(); !strings.HasPrefix(c, "DELETE ") || !strings.Contains(c, "prod") || strings.Contains(c, "secrets=true") {
		t.Error(c)
	}
}

func TestVariables(t *testing.T) {
	t.Parallel()
	f := newFake(t, "")
	d := drive(t, f, 80, 24, onProject)
	d.keys("3", "s")
	d.write("TOKEN").keys("enter").write("hush")
	if strings.Contains(d.shot(), "hush") {
		t.Error("the value is shown")
	}
	d.keys("enter")
	d.has("TOKEN set in prod")
	os.WriteFile(filepath.Join(d.opt.Dir, ".env"), []byte("A=hush1\nB=hush2\n"), 0o600)
	d.keys("i", "enter")
	d.has("A, B")
	d.keys("left", "enter")
	d.has("2 variables set in prod")
	if n := strings.Count(f.changes(), "PUT /env/"+shop+"/prod/"); n != 3 {
		t.Error(f.changes())
	}
	if strings.Contains(d.shot(), "hush") {
		t.Error("a value is shown")
	}
}

func TestDeploy(t *testing.T) {
	t.Parallel()
	f := newFake(t, "")
	d := drive(t, f, 80, 24, onProject)
	os.WriteFile(filepath.Join(d.opt.Dir, "app.py"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(d.opt.Dir, ".env"), []byte("A=1"), 0o644)
	d.keys("D")
	d.has("app.py", "- .env", "does not belong to shop", "the main environment")
	d.keys("e", "down", "enter")
	d.has("environment  dev")
	d.keys("enter")
	d.has("in dev when", "--env") // a long directory may wrap the command anywhere
	d.keys("enter")               // No is the first choice
	if f.changes() != "" {
		t.Error(f.changes())
	}
	d.keys("enter", "left", "enter")
	if !strings.Contains(f.changes(), "POST /repositories/ ") {
		t.Error(f.changes())
	}
}

func TestInvoke(t *testing.T) {
	t.Parallel()
	f := newFake(t, "")
	d := drive(t, f, 80, 24, onProject)
	d.keys("2", "c")
	d.same("invoke-80")
	d.keys("enter", "enter") // the route has a part to fill in
	d.has("write the path")
	d.write("orders/41").keys("enter", "enter", "enter")
	if !strings.Contains(f.seenList(), "/run/"+shop+"/prod/orders/41") {
		t.Error(f.seenList())
	}
	d.has("orders answered 200")
}

func (f *fake) seenList() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.asks, "\n")
}

func TestLogs(t *testing.T) {
	t.Parallel()
	d := drive(t, newFake(t, ""), 80, 24, onProject)
	d.keys("7", "/")
	d.write("stock")
	if s := d.shot(); strings.Contains(s, "saved 41") || !strings.Contains(s, "no stock") {
		t.Error(s)
	}
	d.keys("esc", "up")
	d.has("paused", "> 12:00:00")
	d.keys("enter")
	d.has("> call inv-1")
	d.keys("esc")
	d.has("[Logs]")
}

func TestAccess(t *testing.T) {
	t.Parallel()
	f := newFake(t, "")
	d := drive(t, f, 80, 24, onPlatform)
	d.keys("4", "n")
	d.write("eve").keys("enter", "enter")
	if f.changes() != `POST /users {"email":"","name":"eve"}` {
		t.Error(f.changes())
	}
	for _, want := range []string{"ada, bob", "group web", "cact_ab...", "cact_cd..."} {
		d.keys("tab")
		d.has(want)
	}
	d.keys("n", "enter", "enter")
	d.has("cact_shown_once", "only now")
	d.keys("esc")
	if strings.Contains(d.shot(), "cact_shown_once") {
		t.Error("the token is still shown")
	}
}

func TestRights(t *testing.T) {
	t.Parallel()
	f := newFake(t, "denied")
	d := drive(t, f, 80, 24, onPlatform)
	d.keys("2")
	d.has("(n new)", "(x delete)")
	d.keys("n")
	d.has("you may not do this: it needs project.create")
	d.keys(":")
	d.write("delete")
	d.has("needs project.delete")
}

func TestMouse(t *testing.T) {
	t.Parallel()
	d := drive(t, newFake(t, ""), 140, 40, onProject)
	click := func(what string) {
		time.Sleep(50 * time.Millisecond) // the zones are noted next to the program
		for y, l := range strings.Split(d.shot(), "\n") {
			if x := strings.Index(l, what); x >= 0 {
				d.send(tea.MouseClickMsg{X: len([]rune(l[:x])), Y: y, Button: tea.MouseLeft})
				d.settle()
				return
			}
		}
		t.Fatalf("%s is not there:\n%s", what, d.shot())
	}
	click("Functions")
	d.has("[Functions]")
	click("stock")
	d.has("> stock")
	click("> stock")
	d.has("> stock ", "[Flow]")
	d.keys("esc", "5")
	click("users")
	d.has("called by")
}

func TestOnlyTheVisiblePageAsks(t *testing.T) {
	t.Parallel()
	f := newFake(t, "")
	d := drive(t, f, 80, 24, onProject)
	d.keys("5")
	before := f.seen("/telemetry/map")
	d.send(poll{d.gen})
	d.settle()
	if n := f.seen("/telemetry/map"); n != before+1 {
		t.Error("the page does not ask again", n)
	}
	old := d.gen
	d.keys("8")
	before = f.seen("/telemetry/map")
	d.send(poll{old})
	d.settle()
	if f.seen("/telemetry/map") != before {
		t.Error("a page that was left asks")
	}
	d.send(tea.BlurMsg{})
	before = f.seen("/settings")
	d.send(poll{d.gen})
	d.settle()
	if f.seen("/settings") != before {
		t.Error("it asks without the focus")
	}
	d.has("paused")
	d.send(tea.FocusMsg{})
	d.settle()
	if f.seen("/settings") != before+1 {
		t.Error("the focus does not ask again")
	}
}

func TestOldDataStays(t *testing.T) {
	t.Parallel()
	f := newFake(t, "")
	d := drive(t, f, 80, 24, onProject)
	d.keys("2")
	f.become("failing")
	d.keys("r")
	d.has("orders", "old 0s")
}

func TestResize(t *testing.T) {
	t.Parallel()
	d := drive(t, newFake(t, ""), 140, 40, onProject)
	for i := range 8 {
		d.keys(string(rune('1' + i)))
		for _, s := range [][2]int{{80, 24}, {111, 30}, {40, 10}, {300, 90}, {109, 24}} {
			d.send(tea.WindowSizeMsg{Width: s[0], Height: s[1]})
			d.shot()
		}
	}
	d.send(tea.WindowSizeMsg{Width: 60, Height: 20})
	d.has("80 x 24 is needed")
}

func TestLoopsAndOtherProjectsOnTheMap(t *testing.T) {
	t.Parallel()
	end := func(p, f string) cactus.End { return cactus.End{Project: p, Environment: "prod", Function: f} }
	c := layOut(cactus.Map{Links: []cactus.Link{
		{From: end("p", "a"), To: end("p", "b"), Calls: 5}, {From: end("p", "b"), To: end("p", "a"), Calls: 1}, {From: end("p", "b"), To: end("p", "b"), Calls: 1},
		{From: end("p", "b"), To: end("q", "a"), Calls: 1}, {From: cactus.End{Hidden: true}, To: end("p", "a"), Calls: 9}}}, "p", "prod")
	if got := strings.Join(c.loops(), ", "); got != "b --> a, b --> b" {
		t.Error(got)
	}
	d := drive(t, newFake(t, ""), 80, 24, onProject)
	s, ok := d.draw(&c, -1, 60, 80, 20)
	if !ok || !strings.Contains(s, "a (another project)") {
		t.Error(s)
	}
}

// TestProgram drives the real program once.
func TestProgram(t *testing.T) {
	f := newFake(t, "")
	home := t.TempDir()
	a := newApp(t.Context(), Options{Client: &cactus.Client{BaseURL: f.URL, Token: secret}, Platform: "staging-eu", Project: shop, Dir: home, Mouse: true, Getenv: func(string) string { return home }})
	defer a.close()
	tm := teatest.NewTestModel(t, a, teatest.WithInitialTermSize(140, 40))
	wait := func(s string) {
		teatest.WaitFor(t, tm.Output(), func(b []byte) bool { return bytes.Contains(b, []byte(s)) }, teatest.WithDuration(10*time.Second))
	}
	wait("PROBLEMS")
	tm.Send(press("2"))
	wait("orders")
	tm.Send(press("q"))
	tm.WaitFinished(t, teatest.WithFinalTimeout(10*time.Second))
}
