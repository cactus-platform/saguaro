package command

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cactus-platform/saguaro/cli/internal/ops"
)

type fixture struct {
	srv      *httptest.Server
	uploads  []string // "name|id"
	statuses int
	xrays    int
	tokenReq map[string]any
	revoked  string
	envSet   []string
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env := func(v any) { b, _ := json.Marshal(map[string]any{"data": v}); w.Write(b) }
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/v1/repositories/":
			r.ParseMultipartForm(1 << 20)
			f.uploads = append(f.uploads, r.FormValue("platform.cactus.repository.name")+"|"+r.FormValue("platform.cactus.repository.id"))
			w.WriteHeader(201)
			env(map[string]any{"status": "pending", "repository": map[string]any{"id": "p-1", "name": "shop"}})
		case r.Method == "GET" && r.URL.Path == "/api/v1/repositories/":
			env([]map[string]any{{"id": "p-1", "name": "shop", "status": "ready"}})
		case r.URL.Path == "/api/v1/repositories/p-1/environments":
			env([]map[string]any{{"name": "prod"}, {"name": "staging"}})
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/v1/repositories/"):
			f.statuses++
			env(map[string]any{"id": "p-1", "name": "shop", "status": "ready"})
		case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/api/v1/bindings/"):
			env(map[string]string{})
		case r.Method == "POST" && r.URL.Path == "/api/v1/tokens/":
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			f.tokenReq = in
			w.WriteHeader(201)
			env(map[string]any{"id": "t-1", "name": in["name"], "token": "cact_secret_value"})
		case r.Method == "GET" && r.URL.Path == "/api/v1/tokens/":
			env([]map[string]any{{"id": "t-1", "name": "ci", "prefix": "cact_ab12", "scopes": []string{"deploy"}, "project": "p-1"}, {"id": "t-2", "name": "old", "prefix": "cact_zz99", "scopes": []string{"logs"}, "revoked": true}})
		case r.Method == "DELETE" && strings.HasPrefix(r.URL.Path, "/api/v1/tokens/"):
			f.revoked = strings.TrimPrefix(r.URL.Path, "/api/v1/tokens/")
			w.WriteHeader(204)
		case r.Method == "GET" && r.URL.Path == "/api/v1/env/p-1/prod":
			env(map[string]any{"environment": "prod", "names": []string{"API_KEY", "DB_URL"}})
		case r.Method == "GET" && r.URL.Path == "/api/v1/env/p-1/staging":
			env(map[string]any{"environment": "staging", "names": []string{"API_KEY", "NEW"}})
		case r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/REFUSED"):
			w.WriteHeader(502)
		case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/api/v1/env/p-1/"):
			var in map[string]string
			json.NewDecoder(r.Body).Decode(&in)
			f.envSet = append(f.envSet, strings.TrimPrefix(r.URL.Path, "/api/v1/env/p-1/")+"="+in["value"])
			env(map[string]any{"name": "x", "version": "3"})
		case r.Method == "DELETE" && r.URL.Path == "/api/v1/env/p-1/prod":
			f.envSet = append(f.envSet, "retired prod secrets="+r.URL.Query().Get("secrets"))
			env(map[string]any{"environment": "prod", "secrets_removed": 2})
		case r.Method == "DELETE" && strings.HasPrefix(r.URL.Path, "/api/v1/env/p-1/"):
			f.envSet = append(f.envSet, "deleted "+strings.TrimPrefix(r.URL.Path, "/api/v1/env/p-1/"))
			w.WriteHeader(204)
		case r.URL.Path == "/api/v1/telemetry/xray/inv-9":
			if f.xrays++; f.xrays == 1 {
				w.WriteHeader(202)
				fmt.Fprint(w, `{"error":{"code":"not_yet"}}`)
				return
			}
			env(map[string]any{"invocation": "inv-9", "function": "hello", "start": "cold", "why": "first", "total_us": 1500, "steps": []map[string]any{{"stage": "handler", "took_us": 900}},
				"calls": []map[string]any{{"invocation": "inv-10", "function": "nested"}}})
		case r.URL.Path == "/api/v1/logs/lines":
			env([]map[string]any{{"function": "hello", "message": "since " + r.URL.Query().Get("since")}})
		case strings.HasPrefix(r.URL.Path, "/run/"):
			w.Header().Set("X-Cactus-Invocation-Id", "inv-9")
			if r.Header.Get("X-Cactus-Debug") != "" && !strings.Contains(r.URL.Path, "/prod/") {
				w.Header().Set("X-Cactus-Xray", "/x")
			}
			if strings.Contains(r.URL.Path, "boom") {
				w.WriteHeader(500)
				fmt.Fprint(w, `{"error":{"code":"handler_error"}}`)
				return
			}
			fmt.Fprintf(w, `{"path":%q,"method":%q}`, r.URL.Path, r.Method)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fixture) run(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	a := testApp(t, &out, &errb, strings.NewReader(stdin), nil)
	code := a.Run(context.Background(), append([]string{"--api", f.srv.URL}, args...))
	return code, out.String(), errb.String()
}

func projectDir(t *testing.T) string {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "cactus.yaml"), []byte("version: 1\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "app.py"), []byte("x=1\n"), 0o644)
	return dir
}

func TestDeployRemembersTheProject(t *testing.T) {
	f := newFixture(t)
	dir := projectDir(t)

	code, out, errb := f.run(t, "", "deploy", dir, "--name", "shop")
	if code != 0 || !strings.Contains(out, "project p-1") || !strings.Contains(out, "status: ready") {
		t.Fatalf("%d\n%s\n%s", code, out, errb)
	}
	if ops.ReadProject(dir) != "p-1" {
		t.Fatal("the project id must be remembered")
	}
	if code, _, errb := f.run(t, "", "deploy", dir); code != 0 {
		t.Fatalf("redeploy: %s", errb)
	}
	if len(f.uploads) != 2 || f.uploads[0] != "shop|" || f.uploads[1] != "|p-1" {
		t.Fatalf("the second deploy is a revision of the same project: %v", f.uploads)
	}
	if code, _, _ := f.run(t, "", "deploy", dir, "--wait=false"); code != 0 || f.statuses == 0 {
		t.Fatal("--wait=false must not poll further")
	}
}

func TestDeployLeavesSecretsOut(t *testing.T) {
	f := newFixture(t)
	dir := projectDir(t)
	os.WriteFile(filepath.Join(dir, ".env"), []byte("KEY=hunter2\n"), 0o600)

	code, out, errb := f.run(t, "", "deploy", dir, "--dry-run")
	if code != 0 || len(f.uploads) != 0 || !strings.Contains(out, "app.py") || !strings.Contains(out, "leave out  .env") || !strings.Contains(errb, "2 files") || strings.Contains(out, "hunter2") {
		t.Fatalf("%d %v\n%s\n%s", code, f.uploads, out, errb)
	}
	if code, _, errb = f.run(t, "", "deploy", dir); code != 0 || !strings.Contains(errb, "secrets: .env ") {
		t.Fatalf("%d %s", code, errb)
	}

	big := make([]byte, 11<<20)
	rand.Read(big) // does not compress
	os.WriteFile(filepath.Join(dir, "big"), big, 0o644)
	f.uploads = nil
	if code, _, errb = f.run(t, "", "deploy", dir); code != 1 || len(f.uploads) != 0 || !strings.Contains(errb, ".cactusignore") {
		t.Fatalf("%d %v %s", code, f.uploads, errb)
	}
}

func TestStatusNeedsAProject(t *testing.T) {
	f := newFixture(t)
	cwd, _ := os.Getwd()
	defer os.Chdir(cwd)
	os.Chdir(t.TempDir())
	if code, _, errb := f.run(t, "", "status"); code != 2 || !strings.Contains(errb, "no project") {
		t.Fatalf("%d %s", code, errb)
	}
	code, out, _ := f.run(t, "", "status", "--project", "p-1")
	if code != 0 || !strings.Contains(out, "p-1") || !strings.Contains(out, "ready") {
		t.Fatalf("%d %s", code, out)
	}
}

func TestInvoke(t *testing.T) {
	f := newFixture(t)
	code, out, errb := f.run(t, "", "invoke", "--project", "p-1", "prod", "hello")
	if code != 0 || !strings.Contains(out, `"method":"GET"`) || !strings.Contains(out, "/run/p-1/prod/hello") || !strings.Contains(errb, "inv-9") {
		t.Fatalf("%d\n%s\n%s", code, out, errb)
	}
	// flags may follow the positional arguments; --data switches to POST; @- reads stdin
	code, out, _ = f.run(t, `{"a":1}`, "invoke", "prod", "echo", "--project", "p-1", "--data", "@-")
	if code != 0 || !strings.Contains(out, `"method":"POST"`) {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, errb := f.run(t, "", "invoke", "--project", "p-1", "prod", "boom"); code != 1 || !strings.Contains(errb, "500") {
		t.Fatalf("a failing function must fail the command: %d %s", code, errb)
	}
	if code, _, _ := f.run(t, "", "invoke", "--project", "p-1"); code != 2 {
		t.Fatalf("usage: %d", code)
	}
}

func TestBind(t *testing.T) {
	f := newFixture(t)
	code, out, _ := f.run(t, "", "bind", "acme/shop", "--project", "p-1")
	if code != 0 || !strings.Contains(out, "bound p-1 to github:acme/shop") || !strings.Contains(out, "p-1/sync/webhook-secret") {
		t.Fatalf("%d %s", code, out)
	}
	for _, bad := range [][]string{{"bind", "shop", "--project", "p-1"}, {"bind", "--project", "p-1"}, {"bind", "a/b", "c/d", "--project", "p-1"}} {
		if code, _, _ := f.run(t, "", bad...); code != 2 {
			t.Fatalf("%v: %d", bad, code)
		}
	}
}

func TestUnknownCommandAndHelp(t *testing.T) {
	f := newFixture(t)
	if code, _, errb := f.run(t, "", "frobnicate"); code != 2 || !strings.Contains(errb, "unknown command") {
		t.Fatalf("%d %s", code, errb)
	}
	if code, out, _ := f.run(t, "", "help"); code != 0 || !strings.Contains(out, "deploy") {
		t.Fatalf("%d %s", code, out)
	}
	var out, errb bytes.Buffer
	a := testApp(t, &out, &errb, nil, nil)
	if code := a.Run(context.Background(), nil); code != 2 {
		t.Fatalf("no command: %d", code)
	}
}

func TestTokenCommands(t *testing.T) {
	f := newFixture(t)
	code, out, errb := f.run(t, "", "token", "create", "--name", "ci", "--scopes", "deploy, logs", "--project", "p-1", "--expires-in", "720h")
	if code != 0 || strings.TrimSpace(out) != "cact_secret_value" || !strings.Contains(errb, "only time") {
		t.Fatalf("the secret goes to stdout alone, so it can be captured: %d %q %q", code, out, errb)
	}
	scopes, _ := f.tokenReq["scopes"].([]any)
	if f.tokenReq["name"] != "ci" || len(scopes) != 2 || f.tokenReq["project"] != "p-1" || f.tokenReq["expires_in"] != "720h" {
		t.Fatalf("%v", f.tokenReq)
	}
	code, out, _ = f.run(t, "", "token", "list")
	if code != 0 || !strings.Contains(out, "active") || !strings.Contains(out, "revoked") || !strings.Contains(out, "(project p-1)") || strings.Contains(out, "secret") {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, _ = f.run(t, "", "token", "revoke", "t-1"); code != 0 || f.revoked != "t-1" {
		t.Fatalf("%d %q", code, f.revoked)
	}
	for _, bad := range [][]string{{"token"}, {"token", "create"}, {"token", "revoke"}, {"token", "frob"}} {
		if code, _, _ := f.run(t, "", bad...); code != 2 {
			t.Errorf("%v: %d", bad, code)
		}
	}
}

func TestEnvCommands(t *testing.T) {
	f := newFixture(t)
	code, out, _ := f.run(t, "", "env", "list", "--project", "p-1")
	if code != 0 || out != "API_KEY\nDB_URL\n" {
		t.Fatalf("%d %q", code, out)
	}
	if code, out, _ = f.run(t, "", "env", "set", "--project", "p-1", "--env", "staging", "DB_URL=postgres://a=b"); code != 0 || !strings.Contains(out, "version 3") || strings.Contains(out, "postgres") {
		t.Fatalf("a value must never be echoed: %d %q", code, out)
	}
	f.run(t, "from-stdin\n", "env", "set", "--project", "p-1", "API_KEY")
	file := filepath.Join(t.TempDir(), "key")
	os.WriteFile(file, []byte("from-file"), 0o600)
	f.run(t, "", "env", "set", "--project", "p-1", "FILE_KEY=@"+file)
	f.run(t, "", "env", "unset", "--project", "p-1", "OLD")
	want := "staging/DB_URL=postgres://a=b,prod/API_KEY=from-stdin,prod/FILE_KEY=from-file,deleted prod/OLD"
	if got := strings.Join(f.envSet, ","); got != want {
		t.Fatalf("%s", got)
	}
	code, out, _ = f.run(t, "", "env", "retire", "--project", "p-1", "--secrets")
	if code != 0 || !strings.Contains(out, "2 secrets removed") || f.envSet[len(f.envSet)-1] != "retired prod secrets=true" {
		t.Fatalf("%d %q %v", code, out, f.envSet)
	}
	f.run(t, "", "env", "retire", "--project", "p-1")
	if f.envSet[len(f.envSet)-1] != "retired prod secrets=" {
		t.Fatalf("secrets are kept unless asked: %v", f.envSet)
	}
	for _, bad := range [][]string{{"env"}, {"env", "frob", "--project", "p-1"}, {"env", "set", "--project", "p-1"}, {"env", "unset", "--project", "p-1"}} {
		if code, _, _ := f.run(t, "", bad...); code != 2 {
			t.Errorf("%v: %d", bad, code)
		}
	}
}

func TestEnvImportAndDiff(t *testing.T) {
	f := newFixture(t)
	file := filepath.Join(t.TempDir(), ".env")
	at := func(text string) { os.WriteFile(file, []byte(text), 0o600) }

	at("A=hunter2\nB='two words'\n")
	code, out, errb := f.run(t, "n\n", "env", "import", file, "--project", "p-1")
	if code != 1 || len(f.envSet) != 0 || !strings.Contains(errb, "A, B") {
		t.Fatalf("a no: %d %v %s", code, f.envSet, errb)
	}
	said := out + errb
	code, out, errb = f.run(t, "y\n", "env", "import", file, "--project", "p-1")
	if code != 0 || strings.Join(f.envSet, ",") != "prod/A=hunter2,prod/B=two words" || !strings.Contains(out, "2 variables set in prod") {
		t.Fatalf("a yes: %d %v %s", code, f.envSet, errb)
	}
	said += out + errb

	f.envSet = nil
	at("A=hunter2\nCACTUS_X=1\nb-c=2\nD=\n")
	code, out, errb = f.run(t, "", "env", "import", file, "--project", "p-1", "--yes")
	if code != 1 || len(f.envSet) != 0 || !strings.Contains(errb, "CACTUS_X is reserved") || !strings.Contains(errb, `"b-c"`) || !strings.Contains(errb, "D has no value") {
		t.Fatalf("refused before the first is sent: %d %v %s", code, f.envSet, errb)
	}
	said += out + errb
	at("A=hunter2\nREFUSED=hunter2\nC=hunter2\n")
	code, out, errb = f.run(t, "", "env", "import", file, "--project", "p-1", "--yes")
	if code != 1 || !strings.Contains(errb, "(set: A; not set: REFUSED, C)") {
		t.Fatalf("%d %s", code, errb)
	}
	if said += out + errb; strings.Contains(said, "hunter2") {
		t.Fatalf("a value is shown: %s", said)
	}

	code, out, errb = f.run(t, "", "env", "diff", "prod", "staging", "--project", "p-1")
	if code != 0 || out != "DB_URL  missing in staging\nNEW     missing in prod\n" || !strings.Contains(errb, "1 names are in both") {
		t.Fatalf("%d %q %q", code, out, errb)
	}
}

func TestCompletion(t *testing.T) {
	f := newFixture(t)
	for args, want := range map[string]string{
		"overview s":                       "shop\n",
		"status --project ":                "shop\n",
		"env unset --project shop D":       "DB_URL\n",
		"environment show --project shop ": "prod\nstaging\n",
		"logs --project shop --env st":     "staging\n",
		"environment show --project nope ": "",
		"overview shop ":                   "",
	} {
		typed := strings.Split(args, " ")
		_, out, errb := f.run(t, "", append([]string{"__complete"}, typed...)...)
		if got, _, _ := strings.Cut(out, ":"); got != want || strings.Contains(errb, "using") {
			t.Errorf("%q: %q %q", args, out, errb)
		}
	}
	srv := f.srv.URL
	f.srv.Close()
	f.srv.URL = srv
	if _, out, errb := f.run(t, "", "__complete", "overview", ""); !strings.HasPrefix(out, ":") || strings.Contains(errb, "refused") {
		t.Errorf("an error is shown: %q %q", out, errb)
	}
}

func TestDebugShowsTheXray(t *testing.T) {
	f := newFixture(t)
	code, _, errb := f.run(t, "", "invoke", "--project", "p-1", "--debug", "dev", "hello")
	for _, want := range []string{"cold (first)", "handler", "900µs", "    nested in"} {
		if code != 0 || !strings.Contains(errb, want) {
			t.Errorf("%d %q is missing in %s", code, want, errb)
		}
	}
	if _, _, errb = f.run(t, "", "invoke", "--project", "p-1", "--debug", "prod", "hello"); !strings.Contains(errb, "not a debug call") {
		t.Error(errb)
	}
	if code, out, _ := f.run(t, "", "logs", "--project", "p-1", "--since", "2h"); code != 0 || !strings.Contains(out, "since 2h") {
		t.Errorf("%d %s", code, out)
	}
}

func TestFunctionNames(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.Method + " " + r.URL.Path
		fmt.Fprint(w, `{}`)
	}))
	defer srv.Close()
	for args, want := range map[string]string{
		"invoke prod Admin::set":           "POST /call/" + shopID + "/prod/Admin.set",
		"invoke prod Admin::set --by-name": "POST /call/" + shopID + "/prod/Admin.set",
		"invoke prod Admin.set --by-name":  "POST /call/" + shopID + "/prod/Admin.set",
		"invoke prod files/a::b":           "GET /run/" + shopID + "/prod/files/a::b",
	} {
		var out, errs bytes.Buffer
		a := testApp(t, &out, &errs, strings.NewReader(""), nil)
		if code := a.Run(context.Background(), append([]string{"--api", srv.URL}, append(strings.Fields(args), "--project", shopID)...)); code != 0 || !strings.HasSuffix(asked, want) {
			t.Errorf("%s: %d %q %s", args, code, asked, errs.String())
		}
	}
}
