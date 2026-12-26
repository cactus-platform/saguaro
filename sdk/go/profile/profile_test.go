package profile_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cactus-platform/saguaro/sdk/go/profile"
)

const (
	home    = "https://home.example"
	staging = "https://staging.example"
	other   = "https://other.example"
)

func config() *profile.Config {
	return &profile.Config{Current: "home", Profiles: map[string]profile.Profile{
		"home":    {API: home, Token: "tok-home"},
		"staging": {API: staging, Token: "tok-staging"},
		"out":     {API: other},
	}}
}

func TestConnect(t *testing.T) {
	for _, c := range []struct {
		name string
		opts profile.Options
		env  map[string]string
		want profile.Connection
	}{
		{"the current profile", profile.Options{}, nil,
			profile.Connection{API: home, Token: "tok-home", Profile: "home"}},
		{"the profile of the environment", profile.Options{}, map[string]string{"CACTUS_PROFILE": "staging"},
			profile.Connection{API: staging, Token: "tok-staging", Profile: "staging"}},
		{"the profile option comes before all of the environment", profile.Options{Profile: "staging"},
			map[string]string{"CACTUS_PROFILE": "home", "CACTUS_API": other, "CACTUS_TOKEN": "env"},
			profile.Connection{API: staging, Token: "tok-staging", Profile: "staging"}},
		{"the environment gives the token that the profile option lacks", profile.Options{Profile: "out"},
			map[string]string{"CACTUS_TOKEN": "env"},
			profile.Connection{API: other, Token: "env", Profile: "out"}},
		{"a token never goes to another platform", profile.Options{API: other}, nil,
			profile.Connection{API: other, Withheld: true}},
		{"nor to the one of the environment", profile.Options{}, map[string]string{"CACTUS_API": other},
			profile.Connection{API: other, Withheld: true}},
		{"another spelling is the same platform", profile.Options{API: "https://HOME.example/"}, nil,
			profile.Connection{API: "https://HOME.example/", Token: "tok-home", Profile: "home"}},
		{"options come first", profile.Options{API: other, Token: "opt"},
			map[string]string{"CACTUS_API": staging, "CACTUS_TOKEN": "env"},
			profile.Connection{API: other, Token: "opt"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := config().Connect(c.opts, func(k string) string { return c.env[k] })
			if err != nil || got != c.want {
				t.Fatalf("got %+v, %v; want %+v", got, err, c.want)
			}
		})
	}
}

func TestConnectWithoutProfiles(t *testing.T) {
	got, err := new(profile.Config).Connect(profile.Options{}, func(string) string { return "" })
	if want := (profile.Connection{API: "http://localhost:8080"}); err != nil || got != want {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestConnectRefuses(t *testing.T) {
	none := func(string) string { return "" }
	if _, err := config().Connect(profile.Options{Profile: "nope"}, none); err == nil || !strings.Contains(err.Error(), `no profile "nope"`) {
		t.Fatal(err)
	}
	for _, api := range []string{"home.example", "ftp://home.example", "https://me:pw@home.example", "https://home.example?x=1"} {
		if _, err := config().Connect(profile.Options{API: api}, none); err == nil {
			t.Errorf("%s was accepted", api)
		}
	}
}

func TestSameAPI(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"https://a.example", "https://A.example/", true},
		{"https://a.example", "http://a.example", false},
		{"https://a.example", "https://a.example.evil", false},
		{"https://a.example", "https://a.example:8443", false},
	} {
		if profile.SameAPI(c.a, c.b) != c.same {
			t.Errorf("%s %s", c.a, c.b)
		}
	}
}

func TestSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	path, err := profile.Path(func(k string) string {
		if k == "XDG_CONFIG_HOME" {
			return dir
		}
		return ""
	})
	if err != nil || path != filepath.Join(dir, "cactus", "config.json") {
		t.Fatalf("%s %v", path, err)
	}
	if c, err := profile.Load(path); err != nil || len(c.Profiles) != 0 {
		t.Fatalf("a missing file is empty: %+v %v", c, err)
	}
	if err := config().Save(path); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("only the owner may read it: %v %v", info, err)
	}
	c, err := profile.Load(path)
	if err != nil || c.Current != "home" || c.Profiles["staging"].Token != "tok-staging" {
		t.Fatalf("%+v %v", c, err)
	}
}
