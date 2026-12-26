package command

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

func TestVersionShowsAllParts(t *testing.T) {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.Header.Get("Authorization") != "" {
			t.Error("no token is needed")
		}
		fmt.Fprint(w, `{"data":{"version":"0.1.0","cli":{"recommended":"1.1.0"}}}`)
	}))
	defer srv.Close()
	s := newSession(t)
	s.env["CACTUS_API"], s.env["CACTUS_TOKEN"], s.env["CACTUS_GRAFT"] = srv.URL, "secret", "1.4.0"

	code, first, _ := s.run("", "--version")
	if code != 0 || asked != 0 || !strings.HasPrefix(first, "cactus dev (") || strings.Count(first, "\n") != 1 {
		t.Fatalf("--version is one line, without the network: %d %d %q", code, asked, first)
	}
	want := first + "sdk " + cactus.Version + "\ngraft 1.4.0\nplatform 0.1.0 at " + srv.URL + ", recommends cactus 1.1.0\n"
	if code, out, _ := s.run("", "version"); code != 0 || out != want {
		t.Fatalf("%d\n%s\nwant\n%s", code, out, want)
	}
	_, out, _ := s.run("", "version", "--json")
	var v struct {
		Version, SDK, Graft string
		Platform            struct{ API, Version, Recommended string }
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || v.Version != "dev" || v.Graft != "1.4.0" || v.Platform.Version != "0.1.0" || v.Platform.Recommended != "1.1.0" {
		t.Fatalf("%v %s", err, out)
	}
}

func TestVersionWithoutAnAnswer(t *testing.T) {
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	stop := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-stop }))
	defer slow.Close()
	defer close(stop)
	s := newSession(t)
	s.env["CACTUS_API"] = old.URL
	if code, out, _ := s.run("", "version"); code != 0 || !strings.Contains(out, "platform at "+old.URL+" does not tell its version\n") || !strings.Contains(out, "graft is not used") {
		t.Fatalf("%d %s", code, out)
	}
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "<html>") }))
	defer page.Close()
	s.env["CACTUS_API"] = page.URL
	if code, out, _ := s.run("", "version"); code != 0 || !strings.Contains(out, "does not tell its version\n") {
		t.Fatalf("%d %s", code, out)
	}
	s.env["CACTUS_API"] = slow.URL
	start := time.Now()
	if code, out, _ := s.run("", "version"); code != 0 || !strings.Contains(out, "platform at "+slow.URL+" does not answer\n") {
		t.Fatalf("%d %s", code, out)
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Fatal("it waits for", d)
	}
	if code, out, _ := s.run("", "version", "--profile", "nope"); code != 0 || !strings.Contains(out, `no profile "nope"`) {
		t.Fatalf("%d %s", code, out)
	}
}

func TestCommandsOfGraft(t *testing.T) {
	s := newSession(t)
	_, help, _ := s.run("", "--help")
	for _, c := range []string{"update", "use", "versions", "uninstall"} {
		if !strings.Contains(help, "\n  "+c+" ") {
			t.Errorf("%s is not in the help", c)
		}
	}
	for _, line := range []string{"update", "upgrade 1.2", "update --from-api", "use 1.0.0", "versions --remote --json", "uninstall 1.0.0"} {
		if code, _, errb := s.run("", strings.Fields(line)...); code != 1 || !strings.Contains(errb, "https://github.com/cactus-platform/graft") {
			t.Errorf("%s: %d %s", line, code, errb)
		}
	}
	s.env["CACTUS_GRAFT"] = "1.0.0"
	if code, _, errb := s.run("", "update"); code != 2 || !strings.Contains(errb, "first") {
		t.Errorf("%d %s", code, errb)
	}
	if _, out, _ := s.run("", "__complete", "up"); !strings.Contains(out, "update") {
		t.Error(out)
	}
}
