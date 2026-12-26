// Package ops holds what the commands and the TUI both need to work with a
// project.
package ops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cactus-platform/saguaro/cli/internal/gitstate"
	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// ProjectFile remembers the project of a directory.
const ProjectFile = ".cactus-project"

// Commit names what a deployment was made from.
func Commit(d cactus.Deployment) string {
	s := gitstate.Short(d.Commit)
	if d.Dirty {
		s += " with changes"
	}
	return strings.TrimSpace(output.Clean(s))
}

// Name is how people refer to a deployment.
func Name(d cactus.Deployment) string {
	s := fmt.Sprintf("#%d", d.Number)
	if c := Commit(d); c != "" {
		s += " (" + c + ")"
	}
	return s
}

// Lasted is how long a deployment took, empty while it goes on.
func Lasted(d cactus.Deployment) string {
	if d.FinishedAt == nil {
		return ""
	}
	return d.FinishedAt.Sub(d.StartedAt).Round(time.Second).String()
}

// Earlier returns the deployment that a rollback of e goes to.
func Earlier(ctx context.Context, cl *cactus.Client, project string, e cactus.Environment) (cactus.Deployment, error) {
	list, err := cl.Deployments(ctx, project, e.Name, 200, 0)
	if err != nil {
		return cactus.Deployment{}, err
	}
	i := slices.IndexFunc(list, func(d cactus.Deployment) bool {
		return d.Status == "ready" && (e.Deployment == nil || d.Release != e.Deployment.Release)
	})
	if i < 0 {
		return cactus.Deployment{}, fmt.Errorf("%s has no earlier deployment to go back to", e.Name)
	}
	return list[i], nil
}

// Called names the functions that one was seen to call.
func Called(m cactus.Map, project, env, function string) []string {
	out := []string{}
	for _, l := range m.Links {
		if l.From.Project != project || l.From.Environment != env || l.From.Function != function {
			continue
		}
		name := l.To.Function
		switch {
		case l.To.Hidden:
			name = "another project"
		case l.To.Project != project:
			name += " (another project)"
		case l.To.Environment != env:
			name += " in " + l.To.Environment
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// When writes a time for people, and nothing for none.
func When(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04")
}

// Why says in a few words why something could not be read.
func Why(err error) string {
	var api *cactus.APIError
	if errors.As(err, &api) {
		if api.NoRoute() {
			return "the platform must be upgraded"
		}
		switch api.Status {
		case 403:
			return "not allowed"
		case 503:
			if api.Code == "history_off" {
				return "this platform keeps no history"
			}
			return "not available now"
		}
	}
	return err.Error()
}

// ReadProject returns the project that dir remembers, or nothing.
func ReadProject(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, ProjectFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// WriteProject makes dir remember a project.
func WriteProject(dir, id string) error {
	return os.WriteFile(filepath.Join(dir, ProjectFile), []byte(id+"\n"), 0o644)
}
