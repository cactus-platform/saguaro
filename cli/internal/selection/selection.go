// Package selection keeps the project that the user chose for each platform.
//
// It has a file of its own, next to the one of the profiles: older versions of
// the CLI drop what they do not know when they save that one.
package selection

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/cactus-platform/saguaro/sdk/go/profile"
)

// Selection is a project, and maybe one of its environments.
type Selection struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Environment string `json:"environment,omitempty"`
}

func (s Selection) String() string {
	if s.Environment != "" {
		return s.Name + ", " + s.Environment
	}
	return s.Name
}

// Place is where the TUI was when the user left it.
type Place struct {
	Selection
	Tab string `json:"tab"`
}

type file struct {
	Platforms map[string]Selection `json:"platforms"`      // by profile.Origin
	Left      map[string]Place     `json:"left,omitempty"` // where the TUI was
}

func path(getenv func(string) string) (string, error) {
	p, err := profile.Path(getenv)
	return filepath.Join(filepath.Dir(p), "contexts.json"), err
}

func load(path string) (file, error) {
	var f file
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return f, err
	}
	if err == nil {
		if err := json.Unmarshal(b, &f); err != nil {
			return f, fmt.Errorf("%s: %w", path, err)
		}
	}
	if f.Platforms == nil {
		f.Platforms = map[string]Selection{}
	}
	if f.Left == nil {
		f.Left = map[string]Place{}
	}
	return f, nil
}

// Load returns what is selected for the platform at api. ok is false when
// nothing is.
func Load(getenv func(string) string, api string) (s Selection, ok bool, err error) {
	return get(getenv, api, func(f file) map[string]Selection { return f.Platforms })
}

// Left returns where the TUI was on the platform at api.
func Left(getenv func(string) string, api string) (p Place, ok bool, err error) {
	return get(getenv, api, func(f file) map[string]Place { return f.Left })
}

func get[T any](getenv func(string) string, api string, from func(file) map[string]T) (v T, ok bool, err error) {
	p, err := path(getenv)
	if err != nil {
		return v, false, err
	}
	f, err := load(p)
	if err != nil {
		return v, false, err
	}
	origin, err := profile.Origin(api)
	if err != nil {
		return v, false, err
	}
	v, ok = from(f)[origin]
	return v, ok, nil
}

// Save selects s for the platform at api.
func Save(getenv func(string) string, api string, s Selection) error {
	return change(getenv, api, func(f file, origin string) { f.Platforms[origin] = s })
}

// Clear forgets what is selected for the platform at api.
func Clear(getenv func(string) string, api string) error {
	return change(getenv, api, func(f file, origin string) { delete(f.Platforms, origin) })
}

// Leave remembers where the TUI was on the platform at api.
func Leave(getenv func(string) string, api string, p Place) error {
	return change(getenv, api, func(f file, origin string) { f.Left[origin] = p })
}

// change replaces the file in one step.
func change(getenv func(string) string, api string, edit func(file, string)) error {
	path, err := path(getenv)
	if err != nil {
		return err
	}
	f, err := load(path)
	if err != nil {
		return err
	}
	origin, err := profile.Origin(api)
	if err != nil {
		return err
	}
	edit(f, origin)
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".contexts-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // fails once renamed
	_, err = tmp.Write(append(b, '\n'))
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
