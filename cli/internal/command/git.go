package command

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cactus-platform/saguaro/cli/internal/gitstate"
	"github.com/cactus-platform/saguaro/cli/internal/ops"
	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// gitBlock writes the state of the repository of the directory.
func gitBlock(out output.Printer, s *gitstate.State) error {
	rows := [][]any{{"  Branch", cmp.Or(s.Branch, "none, a commit is checked out")}}
	commit := "none yet"
	if s.Commit != "" {
		commit = gitstate.Short(s.Commit) + " " + s.Subject + ", " + ops.When(&s.Time)
	}
	rows = append(rows, []any{"  Commit", commit}, []any{"  Changes", changes(s)})
	remote := "none"
	if s.Remote != nil {
		remote = s.Remote.Name + " " + s.Remote.URL
	}
	rows = append(rows, []any{"  Remote", remote})
	if s.Ahead != nil {
		rows = append(rows, []any{"  Pushed", fmt.Sprintf("%d ahead and %d behind %s, as of the last fetch", *s.Ahead, *s.Behind, s.Upstream)})
	} else if s.Remote != nil && s.Branch != "" {
		rows = append(rows, []any{"  Pushed", "the branch has no upstream"})
	}
	fmt.Fprint(out.W, "\nGit\n")
	return out.List(rows)
}

// liveBlock writes which commit each environment serves, next to that of the
// directory. git is nil when the directory is not that of the project.
func liveBlock(out output.Printer, envs []cactus.Environment, git *gitstate.State) error {
	var rows [][]any
	for _, e := range envs {
		if kind(e.Kind) != "environment" {
			continue
		}
		rows = append(rows, []any{"  " + e.Name, serves(e, git)})
	}
	if len(rows) == 0 {
		return nil
	}
	fmt.Fprint(out.W, "\nLive\n")
	return out.List(rows)
}

func serves(e cactus.Environment, git *gitstate.State) string {
	d := e.Deployment
	switch {
	case d == nil:
		return "commit not known: deployed before the platform recorded it"
	case d.Commit == "":
		return ops.Name(*d) + ", commit not known"
	case git == nil || git.Commit == "":
		return ops.Name(*d)
	case d.Commit != git.Commit:
		return ops.Name(*d) + ", not your commit"
	case d.Dirty:
		return ops.Name(*d) + ", your commit and changes that were not committed"
	}
	return ops.Name(*d) + ", your commit"
}

func changes(s *gitstate.State) string {
	if s.Changed+s.Untracked == 0 {
		return "none"
	}
	return fmt.Sprintf("%d changed, %d untracked", s.Changed, s.Untracked)
}

// checkBinding compares the remote of the directory with the repository that the
// project is bound to. b is nil when the project is not bound.
func (a *App) checkBinding(s *gitstate.State, b *cactus.Remote) {
	if s == nil || s.Remote == nil {
		return
	}
	owner, name, github := s.Remote.GitHub()
	switch {
	case b == nil && github:
		fmt.Fprintf(a.Err, "the project is not bound to Git; so that pushes deploy it: cactus bind %s/%s\n", owner, name)
	case b == nil || b.Provider != "github":
	case !strings.EqualFold(owner+"/"+name, b.Owner+"/"+b.Name):
		fmt.Fprintf(a.Err, "warning: the project is bound to %s, but this directory has the remote %s\n", b, s.Remote.URL)
	}
}

// readBinding returns nil without an error when the project is not bound.
func readBinding(ctx context.Context, cl *cactus.Client, id string) (*cactus.Remote, error) {
	b, err := cl.Binding(ctx, id)
	var api *cactus.APIError
	if errors.As(err, &api) && api.Status == 404 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// warnUnsaved tells that a deployment holds more than what is in Git.
func (a *App) warnUnsaved(s *gitstate.State) {
	if s == nil {
		return
	}
	var parts []string
	if s.Changed+s.Untracked > 0 {
		parts = append(parts, changes(s)+" and not committed")
	}
	if s.Ahead != nil && *s.Ahead > 0 {
		parts = append(parts, fmt.Sprintf("%d commits not pushed", *s.Ahead))
	}
	if len(parts) > 0 {
		fmt.Fprintf(a.Err, "note: %s; deploy sends the directory as it is\n", strings.Join(parts, "; "))
	}
}
