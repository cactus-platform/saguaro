package command

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/cactus-platform/saguaro/cli/internal/ops"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStatusShowsGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	none := filepath.Join(t.TempDir(), "none")
	t.Setenv("GIT_CONFIG_GLOBAL", none)
	t.Setenv("GIT_CONFIG_SYSTEM", none)
	bound := `{"data":{"provider":"github","owner":"acme","name":"shop"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/bindings/") {
			if bound == "" {
				w.WriteHeader(404)
			}
			w.Write([]byte(bound))
			return
		}
		w.Write([]byte(`{"data":{"id":"` + shopID + `","name":"shop","status":"ready"}}`))
	}))
	defer srv.Close()
	run := func(terminal bool, args ...string) (int, string, string) {
		var out, errs bytes.Buffer
		a := testApp(t, &out, &errs, nil, map[string]string{"NO_COLOR": "1"})
		a.Terminal = terminal
		code := a.Run(context.Background(), append([]string{"--api", srv.URL}, args...))
		return code, out.String(), errs.String()
	}
	t.Chdir(t.TempDir())
	ops.WriteProject(".", shopID)

	if code, out, errs := run(true, "status"); code != 0 || strings.Contains(out, "Git") || errs != "" {
		t.Fatalf("no repository: %d %s %s", code, out, errs)
	}
	if code, _, _ := run(true, "status", "--fetch"); code != 1 {
		t.Fatal("nothing to fetch")
	}
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@github.com:Acme/Shop.git"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	os.WriteFile("new", nil, 0o644)

	if _, out, errs := run(true, "status"); !strings.Contains(out, "Changes  0 changed, 1 untracked") || errs != "" {
		t.Errorf("%s %s", out, errs)
	}
	if _, out, _ := run(false, "status"); out != shopID+"  shop  ready\n" {
		t.Errorf("the output for programs changed: %q", out)
	}
	var v struct {
		ID  string
		Git struct{ Untracked int }
	}
	if _, out, _ := run(false, "status", "--json"); json.Unmarshal([]byte(out), &v) != nil || v.ID != shopID || v.Git.Untracked != 1 {
		t.Errorf("%s", out)
	}
	if _, _, errs := run(false, "deploy", "--wait=false"); !strings.Contains(errs, "1 untracked and not committed") {
		t.Errorf("%s", errs)
	}
	ops.WriteProject(".", shopID) // the answer to the upload has no project
	bound = `{"data":{"provider":"github","owner":"acme","name":"other"}}`
	if _, _, errs := run(true, "status"); !strings.Contains(errs, "bound to github:acme/other") {
		t.Errorf("%s", errs)
	}
	bound = ""
	if _, _, errs := run(true, "status"); !strings.Contains(errs, "cactus bind Acme/Shop") {
		t.Errorf("%s", errs)
	}
	if _, out, _ := run(false, "overview", shopID); !strings.Contains(out, "\nGit\n") {
		t.Errorf("%s", out)
	}
	os.Remove(ops.ProjectFile)
	if _, out, errs := run(false, "overview", shopID); strings.Contains(out, "\nGit\n") || errs != "" {
		t.Errorf("another project: %s %s", out, errs)
	}
}
