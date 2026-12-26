package command

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProgressOnlyForPeople(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(600 * time.Millisecond)
		io.WriteString(w, `{"data":[]}`)
	}))
	defer srv.Close()
	for _, c := range []struct {
		name     string
		terminal bool
		env      map[string]string
		args     string
		shown    bool
	}{
		{"a terminal", true, nil, "project list", true},
		{"no terminal", false, nil, "project list", false},
		{"for programs", true, nil, "project list --json", false},
		{"a terminal without codes", true, map[string]string{"TERM": "dumb"}, "project list", false},
	} {
		var errs bytes.Buffer
		env := map[string]string{"TERM": "xterm"}
		for k, v := range c.env {
			env[k] = v
		}
		a := testApp(t, io.Discard, &errs, nil, env)
		if c.terminal {
			a.Width = func() int { return 80 }
		}
		code := a.Run(context.Background(), append([]string{"--api", srv.URL}, strings.Fields(c.args)...))
		if got := strings.Contains(errs.String(), "asking "+srv.URL); code != 0 || got != c.shown || c.shown && !strings.HasSuffix(errs.String(), "\r\x1b[K") || !c.shown && errs.Len() > 0 {
			t.Errorf("%s: %d %q", c.name, code, errs.String())
		}
	}
}
