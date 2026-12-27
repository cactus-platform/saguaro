package cactus

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDeployChanged(t *testing.T) {
	archive, err := writeZip([]zipped{{name: "app.py", data: []byte("new")}, {name: "lib.py", data: []byte("same")}}, map[string]bool{"app.py": true, "lib.py": true})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, project, missing string // what the platform answers, "" is an older one
		dropped                bool
		sent                   string
		count                  int
	}{
		{"one file changed", "p", `["app.py"]`, false, "app.py", 1},
		{"nothing changed", "p", `[]`, false, "", 0},
		{"everything changed", "p", `["app.py","lib.py"]`, false, "app.py lib.py", 2},
		{"a new project", "", `[]`, false, "app.py lib.py", 2},
		{"an older platform", "p", "", false, "app.py lib.py", 2},
		{"the platform dropped a file", "p", `["app.py"]`, true, "app.py lib.py", 2},
	} {
		sent := ""
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/missing-files") {
				var in struct{ Files map[string]string }
				json.NewDecoder(r.Body).Decode(&in)
				if c.missing == "" {
					http.NotFound(w, r)
					return
				}
				if len(in.Files) != 2 || in.Files["lib.py"] != "0967115f2813a3541eaef77de9d9d5773f1c0c04314b0bbfe4ff3b3b1c55b5d5" {
					t.Errorf("%s: %v", c.name, in.Files)
				}
				io.WriteString(w, `{"data":{"missing":`+c.missing+`}}`)
				return
			}
			f, _, err := r.FormFile("platform.cactus.repository.source")
			if err != nil {
				t.Error(err)
				return
			}
			data, _ := io.ReadAll(f)
			zr, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
			var names []string
			for _, f := range zr.File {
				names = append(names, f.Name)
			}
			sent = strings.Join(names, " ")
			if partial := r.FormValue("platform.cactus.repository.manifest") != ""; partial && c.dropped {
				w.WriteHeader(http.StatusConflict)
				io.WriteString(w, `{"error":{"code":"files_missing","message":"no"}}`)
				return
			} else if partial == (len(names) == 2) {
				t.Errorf("%s: a manifest comes with a part, and only then", c.name)
			}
			if r.FormValue("platform.cactus.deployment.rebuild") != "true" {
				t.Errorf("%s: rebuild was not sent", c.name)
			}
			io.WriteString(w, `{"data":{"repository":{"id":"p"},"deployment":"d"}}`)
		}))
		up, err := (&Client{BaseURL: srv.URL}).DeployChanged(context.Background(), Source{Project: c.project, Name: "shop", Rebuild: true}, archive)
		srv.Close()
		if err != nil || sent != c.sent || up.Sent != c.count || up.Files != 2 || up.Deployment != "d" {
			t.Errorf("%s: sent %q, %+v, %v", c.name, sent, up, err)
		}
	}
}
