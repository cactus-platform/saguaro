package command

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/cactus-platform/saguaro/cli/internal/ops"
	"github.com/cactus-platform/saguaro/cli/internal/selection"
)

const (
	shopID    = "11111111-1111-4111-8111-111111111111"
	billingID = "22222222-2222-4222-8222-222222222222"
	goneID    = "33333333-3333-4333-8333-333333333333"
)

// fakePlatform is an API that notes what it is asked.
func fakePlatform(t *testing.T) (url string, asked *[]string) {
	asked = new([]string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.Method+" "+strings.TrimPrefix(r.URL.String(), "/api/v1"))
		projects := []map[string]string{{"id": shopID, "name": "shop", "status": "ready"}, {"id": billingID, "name": "billing", "status": "ready"}}
		var data any = []any{}
		switch path := strings.TrimPrefix(r.URL.Path, "/api/v1"); {
		case r.Method == "POST" && path == "/repositories/":
			data = map[string]any{"repository": projects[0]}
		case path == "/repositories/":
			data = projects
		case strings.Contains(path, goneID):
			w.WriteHeader(404)
			w.Write([]byte(`{"error":{"code":"repository_not_found","message":"Repository not found"}}`))
			return
		case strings.HasSuffix(path, "/environments"):
			data = []map[string]string{{"name": "prod"}, {"name": "staging"}}
		case path == "/repositories/"+shopID:
			data = projects[0]
		case path == "/repositories/"+billingID:
			data = projects[1]
		case strings.HasPrefix(path, "/env/"):
			data = map[string]any{"names": []string{"A"}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(srv.Close)
	return srv.URL, asked
}

// shell runs commands that share a configuration, in a directory of their own.
func shell(t *testing.T) func(args string) (code int, out, errs string) {
	home := t.TempDir()
	t.Chdir(t.TempDir())
	return func(args string) (int, string, string) {
		var out, errs bytes.Buffer
		a := testApp(t, &out, &errs, strings.NewReader(""), map[string]string{"XDG_CONFIG_HOME": home})
		fields := strings.Fields(args)
		for i, f := range fields {
			if f == "''" {
				fields[i] = ""
			}
		}
		return a.Run(context.Background(), fields), out.String(), errs.String()
	}
}

func TestSelectedProject(t *testing.T) {
	api, asked := fakePlatform(t)
	other, _ := fakePlatform(t)
	run := shell(t)
	at := "--api " + api + " "

	if code, _, errs := run(at + "status"); code != 2 || !strings.Contains(errs, "cactus project use") {
		t.Fatalf("%d %s", code, errs)
	}
	if code, out, errs := run(at + "project use shop --env staging"); code != 0 || out != "using shop, staging\n" || errs != "" {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if code, out, _ := run(at + "project use"); code != 0 || out != "shop, staging\n" {
		t.Fatalf("%d %q", code, out)
	}

	for _, c := range []struct {
		args, asked, says string
	}{
		{"status", "GET /repositories/" + shopID, "using shop (cactus project use)"},
		{"calls", "GET /telemetry/calls?environment=staging&limit=20&project=" + shopID, "using shop, staging ("},
		{"calls --env prod", "GET /telemetry/calls?environment=prod&limit=20&project=" + shopID, "using shop, prod ("},
		{"calls --env ''", "GET /telemetry/calls?limit=20&project=" + shopID, "using shop ("},
		{"env list", "GET /env/" + shopID + "/staging", "using shop, staging ("},
		// The environment belongs to the selected project.
		{"env list --project " + billingID, "GET /env/" + billingID + "/prod", ""},
		{"calls --project " + billingID, "GET /telemetry/calls?limit=20&project=" + billingID, ""},
		{"status --project billing", "GET /repositories/ GET /repositories/" + billingID, ""},
	} {
		*asked = nil
		code, _, errs := run(at + c.args)
		if code != 0 || strings.Join(*asked, " ") != c.asked || !strings.HasPrefix(errs, c.says) || c.says == "" && errs != "" {
			t.Errorf("%s: %d asked %v, said %q", c.args, code, *asked, errs)
		}
	}

	if code, _, _ := run("--api " + other + " status"); code != 2 {
		t.Error("the project of a platform was used on another")
	}
	*asked = nil
	if code, _, errs := run(at + "env retire"); code != 2 || len(*asked) != 0 || !strings.Contains(errs, "env retire") {
		t.Errorf("env retire uses the selection: %d %v %s", code, *asked, errs)
	}

	if err := ops.WriteProject(".", billingID); err != nil {
		t.Fatal(err)
	}
	if _, _, errs := run(at + "project use shop"); !strings.Contains(errs, "comes first") {
		t.Errorf("%q", errs)
	}
	*asked = nil
	if _, _, errs := run(at + "calls"); strings.Join(*asked, " ") != "GET /telemetry/calls?limit=20&project="+billingID || errs != "" {
		t.Errorf("the directory comes first: %v %q", *asked, errs)
	}
	os.Remove(ops.ProjectFile)

	if code, _, _ := run(at + "project use --clear"); code != 0 {
		t.Fatal(code)
	}
	if code, _, _ := run(at + "status"); code != 2 {
		t.Error("the selection is still there")
	}
}

func TestDeployIgnoresTheSelection(t *testing.T) {
	api, asked := fakePlatform(t)
	run := shell(t)
	run("--api " + api + " project use billing")
	os.WriteFile("cactus.yaml", []byte("version: 1\n"), 0o644)
	*asked = nil
	if code, _, errs := run("--api " + api + " deploy --wait=false"); code != 0 || strings.Contains(errs, "using") {
		t.Fatalf("%d %s", code, errs)
	}
	if got := ops.ReadProject("."); got != shopID {
		t.Fatalf("a new project was expected, not %s", got)
	}
}

func TestSelectedProjectIsGone(t *testing.T) {
	api, _ := fakePlatform(t)
	home := t.TempDir()
	t.Chdir(t.TempDir())
	env := map[string]string{"XDG_CONFIG_HOME": home}
	var out, errs bytes.Buffer
	a := testApp(t, &out, &errs, nil, env)
	if err := selection.Save(a.Getenv, api, selection.Selection{ID: goneID, Name: "old"}); err != nil {
		t.Fatal(err)
	}
	if code := a.Run(context.Background(), []string{"--api", api, "status"}); code != 1 || !strings.Contains(errs.String(), "old may no longer exist") {
		t.Fatalf("%d %s", code, errs.String())
	}
}

func TestChoosingAProject(t *testing.T) {
	api, _ := fakePlatform(t)
	run := shell(t)
	run("--api " + api + " project use shop")
	if code, _, _ := run("--api " + api + " project use nothing"); code != 1 {
		t.Error("an unknown project cannot be selected")
	}
	if code, _, _ := run("--api " + api + " project use --env staging"); code != 0 {
		t.Error("the environment can be changed alone")
	}
	if _, _, errs := run("--api " + api + " project use --env nope"); !strings.Contains(errs, "nothing is deployed to nope") {
		t.Error(errs)
	}
}
