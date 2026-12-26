package command

import (
	"io"
	"testing"
)

// testApp has a configuration of its own, never the one of the developer.
func testApp(t *testing.T, out, err io.Writer, in io.Reader, env map[string]string) *App {
	t.Helper()
	home := t.TempDir()
	return &App{Out: out, Err: err, In: in, Getenv: func(k string) string {
		if v, ok := env[k]; ok {
			return v
		}
		if k == "XDG_CONFIG_HOME" {
			return home
		}
		return ""
	}}
}
