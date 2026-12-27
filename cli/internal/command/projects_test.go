package command

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProjectCommands(t *testing.T) {
	var changes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		shop := map[string]string{"id": "p-1", "name": "my shop", "status": "ready"}
		reply := func(v any) { _ = json.NewEncoder(w).Encode(map[string]any{"data": v}) }
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/environments/dev"):
			reply(map[string]any{"name": "dev", "kind": "env", "addresses": []string{"https://api.example", "/a/shop/dev"}, "functions": []map[string]any{{"name": "hello", "routes": []string{"GET /hello"}}}})
		case r.Method == "GET" && r.URL.Path == "/api/v1/env/p-1/dev":
			w.WriteHeader(403)
		case strings.HasSuffix(r.URL.Path, "/environments"):
			reply([]map[string]any{{"name": "prod", "functions": []map[string]any{{"name": "hello", "routes": []string{"GET /hello"}}}}, {"name": "dev"}})
		case r.Method == "GET":
			reply([]any{shop, map[string]string{"id": "p-2", "name": "other", "status": "empty"}})
		default:
			changes = append(changes, strings.TrimSpace(r.Method+" "+r.URL.String()+" "+string(body)))
			reply(map[string]any{"repository": shop})
		}
	}))
	defer srv.Close()

	for _, c := range []struct {
		args, stdin string
		code        int
		out, change string
	}{
		{"project list", "", 0, "p-2  other", ""},
		{"list --project p-1", "", 0, "prod  hello           GET /hello\ndev   (no functions)\n", ""},
		{"project create shop", "", 0, "p-1\n", `POST /api/v1/repositories/ {"name":"shop"}`},
		{"project edit other --name new", "", 0, "other renamed to new", `PATCH /api/v1/repositories/p-2 {"name":"new"}`},
		{"project edit other", "", 2, "", ""},
		{"project delete p-1", "my shop\n", 0, "my shop deleted", "DELETE /api/v1/repositories/p-1"},
		{"project delete p-1", "shop\n", 1, "", ""},
		{"project delete p-1", "", 1, "", ""},
		{"project delete p-1 --yes --force", "", 0, "deleted", "DELETE /api/v1/repositories/p-1?force=true"},
		{"project delete nothing --yes", "", 1, "", ""},
		{"environment list --project p-1", "", 0, "prod  environment  1", ""},
		{"environment show dev --project p-1", "", 0, "  hello  GET /hello\n\nVariables\n  not allowed\n", ""},
		{"environment show dev --project p-1", "", 0, "Addresses\n  https://api.example\n  http://", ""},
		{"environment show dev --project p-1 --json", "", 0, `"variables": null`, ""},
		{"environment retire dev --project p-1", "dev\n", 0, "dev retired", "DELETE /api/v1/env/p-1/dev"},
		{"environment retire dev --project p-1", "prod\n", 1, "", ""},
		{"environment retire dev --project p-1 --yes --secrets", "", 0, "dev retired", "DELETE /api/v1/env/p-1/dev?secrets=true"},
		{"environment retire", "", 2, "", ""},
		{"project", "", 2, "", ""},
		{"project explode", "", 2, "", ""},
	} {
		changes = nil
		var out, errs bytes.Buffer
		a := testApp(t, &out, &errs, strings.NewReader(c.stdin), nil)
		code := a.Run(context.Background(), append([]string{"--api", srv.URL}, strings.Fields(c.args)...))
		if code != c.code || !strings.Contains(out.String(), c.out) || strings.Join(changes, ";") != c.change {
			t.Errorf("%s: %d %q %q %v", c.args, code, out.String(), errs.String(), changes)
		}
	}
}
