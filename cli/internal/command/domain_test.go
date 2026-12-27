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

func TestDomainCommands(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(r.URL.Path, "/domains") {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]string{"id": "p-1", "name": "shop"}}})
			return
		}
		asked = append(asked, strings.TrimSpace(r.Method+" "+strings.TrimPrefix(r.URL.Path, "/api/v1/repositories/p-1/domains")+" "+string(b)))
		waiting := map[string]any{"host": "api.example", "environment": "prod", "record": map[string]string{"type": "TXT", "name": "_cactus.api.example", "value": "cactus-domain=x"}}
		done := map[string]any{"host": "api.example", "environment": "prod", "verified_at": "2026-01-02T03:04:05Z"}
		var data any = waiting
		switch {
		case r.Method == "GET":
			data = []any{waiting}
		case strings.HasSuffix(r.URL.Path, "/late.example/verify"):
			w.WriteHeader(409)
			_, _ = w.Write([]byte(`{"error":{"code":"domain_not_verified","message":"The DNS has no TXT record yet"}}`))
			return
		case strings.HasSuffix(r.URL.Path, "/verify"), strings.Contains(string(b), `"trust":true`):
			data = done
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()
	for _, c := range []struct {
		args string
		code int
		has  string
		asks string
	}{
		{"domain list", 0, "api.example  prod  waits for its DNS record", "GET"},
		{"domain add api.example", 0, "TXT  _cactus.api.example  cactus-domain=x", `POST  {"environment":"prod","host":"api.example","trust":false}`},
		{"domain add api.example --env dev --trust", 0, "leads to prod", `POST  {"environment":"dev","host":"api.example","trust":true}`},
		{"domain verify api.example", 0, "leads to prod", "POST /api.example/verify"},
		{"domain verify late.example", 1, "no TXT record yet", "POST /late.example/verify"},
		{"domain remove api.example", 0, "removed", "DELETE /api.example"},
		{"domain add", 2, "", ""},
		{"domain", 2, "", ""},
	} {
		asked = nil
		var out, errs bytes.Buffer
		a := testApp(t, &out, &errs, strings.NewReader(""), nil)
		code := a.Run(context.Background(), append([]string{"--api", srv.URL}, strings.Fields(c.args+" --project p-1")...))
		if code != c.code || !strings.Contains(out.String()+errs.String(), c.has) || strings.Join(asked, ";") != c.asks {
			t.Errorf("%s: %d %q %q %v", c.args, code, out.String(), errs.String(), asked)
		}
	}
}
