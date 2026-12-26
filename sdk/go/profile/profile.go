// Package profile keeps the platforms that the user logged in to, with the token
// for each, and chooses the one to use. The tools of Cactus share its file, so
// that they agree on the platform in use.
package profile

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Profile is one Cactus platform.
type Profile struct {
	API   string `json:"api"`
	Token string `json:"token,omitempty"`
}

// Config is the content of the file.
type Config struct {
	Current  string             `json:"current,omitempty"`
	Profiles map[string]Profile `json:"profiles"`
}

// DefaultAPI is the platform when nothing chooses one.
const DefaultAPI = "http://localhost:8080"

// Options are what the user gave for one command. They come before the
// environment, which comes before the profile.
type Options struct {
	API, Token, Profile string
}

// Connection is the platform to talk to.
type Connection struct {
	API, Token string
	Profile    string // the name of its profile, empty if it is not from one
	Withheld   bool   // the profile has a token, but for another platform
}

// Choose picks the platform and the token, reading $CACTUS_API, $CACTUS_TOKEN
// and $CACTUS_PROFILE. The token of a profile is only ever given for its platform.
func (c *Config) Choose(o Options, getenv func(string) string) (Connection, error) {
	chosen := cmp.Or(o.Profile, getenv("CACTUS_PROFILE"))
	name := cmp.Or(chosen, c.Current)
	p, ok := c.Profiles[name]
	if chosen != "" && !ok {
		return Connection{}, fmt.Errorf("no profile %q: see cactus profile list", chosen)
	}
	envAPI, envToken := getenv("CACTUS_API"), getenv("CACTUS_TOKEN")
	if o.Profile != "" { // an option too, so it comes before the environment
		envAPI = ""
		if p.Token != "" {
			envToken = ""
		}
	}
	conn := Connection{API: cmp.Or(o.API, envAPI, p.API, DefaultAPI), Token: cmp.Or(o.Token, envToken)}
	if ok && SameAPI(conn.API, p.API) {
		conn.Profile = name
		conn.Token = cmp.Or(conn.Token, p.Token)
	} else {
		conn.Withheld = conn.Token == "" && p.Token != ""
	}
	return conn, CheckAPI(conn.API)
}

// Path is where the file is.
func Path(getenv func(string) string) (string, error) {
	dir := getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(dir) { // relative paths are to be ignored, says the XDG specification
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "cactus", "config.json"), nil
}

// Load reads the file. A missing one is an empty Config.
func Load(path string) (*Config, error) {
	c := &Config{}
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if err := json.Unmarshal(b, c); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if c.Profiles == nil {
		c.Profiles = map[string]Profile{}
	}
	return c, nil
}

// Save replaces the file in one step. Only its owner can read it.
func (c *Config) Save(path string) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".config-*") // with mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // fails once renamed
	_, err = f.Write(append(b, '\n'))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// SameAPI reports whether two URLs are the same platform, so that a token may
// be sent to one if it is for the other.
func SameAPI(a, b string) bool {
	x, errX := Origin(a)
	y, errY := Origin(b)
	return errX == nil && errY == nil && x == y
}

// Origin is the one spelling of the URL of a platform, to compare it or to keep
// something for it.
func Origin(api string) (string, error) {
	if err := CheckAPI(api); err != nil {
		return "", err
	}
	u, err := url.Parse(api)
	if err != nil {
		return "", err
	}
	return strings.ToLower(u.Scheme+"://"+u.Host) + strings.TrimRight(u.Path, "/"), nil
}

// CheckAPI refuses what cannot be the URL of an API.
func CheckAPI(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%q is not the URL of an API, such as https://api.example.com", s)
	}
	return nil
}
