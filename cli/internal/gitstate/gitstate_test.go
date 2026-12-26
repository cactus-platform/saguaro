package gitstate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// run calls git without the configuration of the developer.
func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRead(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	empty := filepath.Join(t.TempDir(), "none")
	t.Setenv("GIT_CONFIG_GLOBAL", empty)
	t.Setenv("GIT_CONFIG_SYSTEM", empty)
	ctx := context.Background()

	if s := Read(ctx, t.TempDir()); s != nil {
		t.Fatalf("not a repository: %+v", s)
	}
	dir := t.TempDir()
	run(t, dir, "init", "-q")
	write(t, dir, "a", "1")
	write(t, dir, projectFile, "id")
	s := Read(ctx, dir)
	if s == nil || s.Branch != "main" || s.Commit != "" || s.Untracked != 1 || s.Remote != nil || s.Ahead != nil {
		t.Fatalf("no commit yet: %+v", s)
	}

	run(t, dir, "add", "a")
	run(t, dir, "commit", "-qm", "first: it works")
	write(t, dir, "a", "2")
	if s = Read(ctx, dir); len(s.Commit) != 40 || s.Subject != "first: it works" || s.Time.IsZero() || s.Changed != 1 || s.Untracked != 0 || s.Upstream != "" {
		t.Fatalf("one commit: %+v", s)
	}

	remote := t.TempDir()
	run(t, remote, "init", "-q", "--bare")
	run(t, dir, "remote", "add", "origin", "https://ada:secret@github.com/acme/other.git")
	run(t, dir, "remote", "add", "work", remote)
	if s = Read(ctx, dir); s.Remote.Name != "origin" || s.Remote.URL != "https://github.com/acme/other.git" {
		t.Fatalf("origin, without credentials: %+v", s.Remote)
	}
	run(t, dir, "push", "-qu", "work", "main")
	run(t, dir, "commit", "-qam", "second")
	if s = Read(ctx, dir); s.Remote.Name != "work" || s.Upstream != "work/main" || *s.Ahead != 1 || *s.Behind != 0 {
		t.Fatalf("the remote of the upstream: %+v", s)
	}

	// Someone else pushes: only a fetch tells.
	other := t.TempDir()
	run(t, other, "clone", "-q", "-b", "main", remote, ".")
	write(t, other, "b", "1")
	run(t, other, "add", "b")
	run(t, other, "commit", "-qm", "theirs")
	run(t, other, "push", "-q", "origin", "main")
	if s = Read(ctx, dir); *s.Behind != 0 {
		t.Fatalf("read used the network: %+v", s)
	}
	if err := Fetch(ctx, dir, *s.Remote); err != nil {
		t.Fatal(err)
	}
	if s = Read(ctx, dir); *s.Behind != 1 || *s.Ahead != 1 {
		t.Fatalf("after a fetch: %+v", s)
	}
	run(t, dir, "remote", "set-url", "origin", "https://ada:secret@localhost:1/x.git")
	if err := Fetch(ctx, dir, Remote{Name: "origin"}); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("a failed fetch: %v", err)
	}

	run(t, dir, "checkout", "-q", "--detach")
	if s = Read(ctx, dir); s.Branch != "" || s.Commit == "" {
		t.Fatalf("detached: %+v", s)
	}
}

func TestRemote(t *testing.T) {
	for raw, want := range map[string]struct{ clean, slug string }{
		"https://github.com/acme/shop.git":        {"https://github.com/acme/shop.git", "acme/shop"},
		"https://token@github.com/acme/shop":      {"https://github.com/acme/shop", "acme/shop"},
		"https://a:b%@github.com/acme/shop":       {"https://github.com/acme/shop", "acme/shop"},
		"git@github.com:acme/shop.git":            {"git@github.com:acme/shop.git", "acme/shop"},
		"ssh://git:pw@github.com:22/acme/shop":    {"ssh://git@github.com:22/acme/shop", "acme/shop"},
		"https://gitlab.com/acme/shop":            {"https://gitlab.com/acme/shop", ""},
		"https://example.com/x?private_token=abc": {"https://example.com/x", ""},
		"../elsewhere":                            {"../elsewhere", ""},
	} {
		r := Remote{URL: Clean(raw)}
		owner, name, ok := r.GitHub()
		slug := ""
		if ok {
			slug = owner + "/" + name
		}
		if r.URL != want.clean || slug != want.slug {
			t.Errorf("%s: %q %q", raw, r.URL, slug)
		}
	}
	if r := choose([]Remote{{Name: "a"}, {Name: "b"}}, ""); r != nil {
		t.Errorf("nothing tells which one: %v", r)
	}
	if r := choose([]Remote{{Name: "a"}}, ""); r == nil {
		t.Error("the only one")
	}
}
