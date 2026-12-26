package command

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cactus-platform/saguaro/cli/internal/config"
)

// platform is an API that knows one token, and keeps the last one it was sent.
func platform(t *testing.T, token string) (url string, sent *string) {
	sent = new(string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*sent = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if *sent != token {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":{"code":"unauthorized","message":"who are you"}}`)
			return
		}
		fmt.Fprint(w, `{"data":{"user":"ada","rights":[]}}`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, sent
}

type session struct {
	t   *testing.T
	env map[string]string
}

func newSession(t *testing.T) session {
	return session{t, map[string]string{"XDG_CONFIG_HOME": t.TempDir()}}
}

func (s session) file() string {
	return filepath.Join(s.env["XDG_CONFIG_HOME"], "cactus", "config.json")
}

func (s session) run(stdin string, args ...string) (int, string, string) {
	s.t.Helper()
	var out, errb bytes.Buffer
	code := testApp(s.t, &out, &errb, strings.NewReader(stdin), s.env).Run(context.Background(), args)
	return code, out.String(), errb.String()
}

func TestLoginAndProfiles(t *testing.T) {
	one, sentOne := platform(t, "tok-1")
	two, sentTwo := platform(t, "tok-2")
	s := newSession(t)

	if code, _, errb := s.run("wrong\n", "login", "--api", one, "--with-token"); code != 1 || !strings.Contains(errb, "not logged in") {
		t.Fatalf("%d %s", code, errb)
	}
	if _, err := os.Stat(s.file()); err == nil {
		t.Fatal("a refused token must not be kept")
	}
	if code, _, _ := s.run("", "login", "--api", one); code != 2 {
		t.Fatal("without a terminal, login must ask for --with-token")
	}
	if code, out, errb := s.run("tok-1\n", "login", "--profile", "one", "--api", one, "--with-token"); code != 0 || !strings.Contains(out, "as ada") {
		t.Fatalf("%d %s %s", code, out, errb)
	}
	if info, err := os.Stat(s.file()); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", info, err)
	}
	// a second platform does not replace the first, even without a name for it
	if code, _, errb := s.run("tok-2", "login", "--api", two, "--with-token"); code != 0 {
		t.Fatal(errb)
	}
	host := strings.TrimPrefix(two, "http://")
	if code, _, _ := s.run("", "me"); code != 0 || *sentTwo != "tok-2" {
		t.Fatalf("the last login is in use: %d %q", code, *sentTwo)
	}
	if code, _, _ := s.run("", "me", "--profile", "one"); code != 0 || *sentOne != "tok-1" {
		t.Fatal("--profile must choose")
	}
	if code, _, _ := s.run("", "profile", "use", "one"); code != 0 {
		t.Fatal("profile use")
	}
	_, out, _ := s.run("", "profile", "list", "--json")
	var list []map[string]any
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list) != 2 || strings.Contains(out, "tok-") {
		t.Fatalf("%v %s", err, out)
	}
	if code, _, errb := s.run("", "me", "--profile", "none"); code != 1 || !strings.Contains(errb, `no profile "none"`) {
		t.Fatalf("%d %s", code, errb)
	}
	if code, _, _ := s.run("", "logout"); code != 0 {
		t.Fatal("logout")
	}
	if code, _, errb := s.run("", "me"); code != 1 || *sentOne != "" || !strings.Contains(errb, "cactus login") {
		t.Fatalf("%d %q %s", code, *sentOne, errb)
	}
	// the URL is still known
	if code, out, _ := s.run("tok-1", "login", "--with-token"); code != 0 || !strings.Contains(out, "profile one") {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, _ := s.run("", "profile", "delete", host); code != 0 {
		t.Fatal("profile delete")
	}
	if b, _ := os.ReadFile(s.file()); strings.Contains(string(b), "tok-2") {
		t.Fatalf("%s", b)
	}
}

func TestATokenOnlyGoesToItsPlatform(t *testing.T) {
	mine, sentMine := platform(t, "tok-1")
	other, sentOther := platform(t, "tok-2")
	s := newSession(t)
	s.run("tok-1", "login", "--profile", "mine", "--api", mine, "--with-token")

	*sentOther = "none"
	code, _, errb := s.run("", "me", "--api", other)
	if code != 1 || *sentOther != "" || !strings.Contains(errb, "was not sent") {
		t.Fatalf("%d %q %s", code, *sentOther, errb)
	}
	s.env["CACTUS_API"] = other
	*sentOther = "none"
	if s.run("", "me"); *sentOther != "" {
		t.Fatalf("CACTUS_API must not get the token of a profile: %q", *sentOther)
	}
	s.env["CACTUS_TOKEN"] = "tok-2"
	if code, _, _ := s.run("", "me"); code != 0 {
		t.Fatal("the environment comes before the current profile")
	}
	if code, _, _ := s.run("", "me", "--profile", "mine"); code != 0 || *sentMine != "tok-1" {
		t.Fatal("--profile comes before the environment")
	}
	if s.run("", "me", "--token", "flag"); *sentOther != "flag" {
		t.Fatalf("--token comes first: %q", *sentOther)
	}
}

func TestSameAPI(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"https://a.example", "https://A.example/", true},
		{"https://a.example", "http://a.example", false},
		{"https://a.example", "https://a.example.evil", false},
		{"https://a.example", "https://a.example:8443", false},
	} {
		if config.SameAPI(c.a, c.b) != c.same {
			t.Errorf("%s %s", c.a, c.b)
		}
	}
}
