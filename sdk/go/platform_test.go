package cactus

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPlatform(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v1/version" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		w.Write([]byte(`{"data":{"version":"0.1.0","cli":{"recommended":"1.1.0"}}}`))
	}))
	defer srv.Close()
	p, err := (&Client{BaseURL: srv.URL}).Platform(context.Background())
	if err != nil || p.Version != "0.1.0" || p.CLI.Recommended != "1.1.0" {
		t.Fatalf("%+v %v", p, err)
	}
}
