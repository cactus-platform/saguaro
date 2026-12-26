package selection

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLeaveKeepsTheSelection(t *testing.T) {
	home := t.TempDir()
	getenv := func(k string) string {
		if k == "XDG_CONFIG_HOME" {
			return home
		}
		return ""
	}
	const api, other = "https://a.example.com", "https://b.example.com"
	if _, ok, err := Left(getenv, api); ok || err != nil {
		t.Fatal(ok, err)
	}
	chosen := Selection{ID: "1", Name: "shop", Environment: "dev"}
	left := Place{Selection{ID: "2", Name: "billing"}, "Logs"}
	if err := Save(getenv, api, chosen); err != nil {
		t.Fatal(err)
	}
	if err := Leave(getenv, api, left); err != nil {
		t.Fatal(err)
	}
	if s, ok, err := Load(getenv, api); s != chosen || !ok || err != nil {
		t.Error(s, ok, err)
	}
	if p, ok, err := Left(getenv, api+"/"); p != left || !ok || err != nil {
		t.Error(p, ok, err)
	}
	if err := Clear(getenv, api); err != nil {
		t.Fatal(err)
	}
	if p, _, _ := Left(getenv, api); p != left {
		t.Error("clearing the selection forgot where the interface was", p)
	}
	if _, ok, _ := Left(getenv, other); ok {
		t.Error("another platform has the place")
	}
	if runtime.GOOS == "windows" { // it has no such modes
		return
	}
	files, _ := filepath.Glob(filepath.Join(home, "*", "*"))
	for _, f := range files {
		if i, err := os.Stat(f); err != nil || i.Mode().Perm() != 0o600 {
			t.Error(f, i.Mode(), err)
		}
	}
}
