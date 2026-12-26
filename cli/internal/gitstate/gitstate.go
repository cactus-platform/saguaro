// Package gitstate reads the state of the Git repository that a directory is in,
// with the git program. It never changes files.
package gitstate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// State is where a directory stands.
type State struct {
	Branch    string    `json:"branch,omitempty"` // empty when a commit is checked out
	Commit    string    `json:"commit,omitempty"` // empty before the first one
	Subject   string    `json:"subject,omitempty"`
	Time      time.Time `json:"time,omitzero"`
	Changed   int       `json:"changed"` // files below the directory, as Untracked
	Untracked int       `json:"untracked"`
	Remote    *Remote   `json:"remote,omitempty"`
	Upstream  string    `json:"upstream,omitempty"`
	// Ahead and Behind compare with the upstream, as of the last fetch. They are
	// nil without one.
	Ahead  *int `json:"ahead,omitempty"`
	Behind *int `json:"behind,omitempty"`
}

// Remote is a remote repository. URL has no credentials.
type Remote struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

const (
	readTime  = 5 * time.Second
	fetchTime = 2 * time.Minute
)

// projectFile is written by the first deploy, so it is no change of the user.
const projectFile = ".cactus-project"

func git(ctx context.Context, dir string, limit time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	cmd.WaitDelay = time.Second // a helper of git may keep the pipes open
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("git %s took more than %s", args[0], limit)
	}
	if text := strings.TrimSpace(errs.String()); err != nil && text != "" {
		err = errors.New(userinfo.ReplaceAllString(text, "://"))
	}
	return out.String(), err
}

var userinfo = regexp.MustCompile(`://[^/\s]*@`)

// Read returns the state of dir, or nil when it is not in a repository or git is
// not installed.
func Read(ctx context.Context, dir string) *State {
	status, err := git(ctx, dir, readTime, "status", "--porcelain=v2", "--branch", "--", ".")
	if err != nil {
		return nil
	}
	s := &State{}
	for line := range strings.Lines(status) {
		s.read(strings.TrimRight(line, "\r\n"))
	}
	if s.Commit != "" {
		if log, err := git(ctx, dir, readTime, "log", "-1", "--no-show-signature", "--format=%ct%n%s"); err == nil {
			at, subject, _ := strings.Cut(strings.TrimSpace(log), "\n")
			if sec, err := strconv.ParseInt(at, 10, 64); err == nil {
				s.Time = time.Unix(sec, 0)
			}
			s.Subject = subject
		}
	}
	if list, err := git(ctx, dir, readTime, "remote", "-v"); err == nil {
		s.Remote = choose(remotes(list), s.Upstream)
	}
	return s
}

func (s *State) read(line string) {
	kind, rest, _ := strings.Cut(line, " ")
	switch kind {
	case "#":
		key, value, _ := strings.Cut(rest, " ")
		switch key {
		case "branch.oid":
			if value != "(initial)" {
				s.Commit = value
			}
		case "branch.head":
			if value != "(detached)" {
				s.Branch = value
			}
		case "branch.upstream":
			s.Upstream = value
		case "branch.ab":
			var ahead, behind int
			if _, err := fmt.Sscanf(value, "+%d -%d", &ahead, &behind); err == nil {
				s.Ahead, s.Behind = &ahead, &behind
			}
		}
	case "1", "2", "u":
		s.Changed++
	case "?":
		if path.Base(rest) != projectFile {
			s.Untracked++
		}
	}
}

func remotes(list string) (out []Remote) {
	for line := range strings.Lines(list) {
		name, rest, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if u, fetch := strings.CutSuffix(rest, " (fetch)"); ok && fetch {
			out = append(out, Remote{name, Clean(u)})
		}
	}
	return out
}

// choose picks the remote of the upstream, else origin, else the only one.
func choose(all []Remote, upstream string) *Remote {
	var best *Remote
	for i, r := range all {
		if strings.HasPrefix(upstream, r.Name+"/") && (best == nil || len(r.Name) > len(best.Name)) {
			best = &all[i]
		}
	}
	if best != nil {
		return best
	}
	for i, r := range all {
		if r.Name == "origin" {
			return &all[i]
		}
	}
	if len(all) == 1 {
		return &all[0]
	}
	return nil
}

// Clean removes credentials from the URL of a remote.
func Clean(raw string) string {
	if !strings.Contains(raw, "://") {
		return raw // a path, or git@host:path, which cannot have a password
	}
	u, err := url.Parse(raw)
	if err != nil {
		return userinfo.ReplaceAllString(raw, "://")
	}
	if u.Scheme == "ssh" && u.User != nil {
		u.User = url.User(u.User.Username()) // the account, such as git
	} else {
		u.User = nil
	}
	u.RawQuery, u.Fragment = "", ""
	return u.String()
}

var scp = regexp.MustCompile(`^(?:[^@/]+@)?([^:/]+):(.+)$`)

// GitHub returns the owner and the name of a repository on github.com.
func (r Remote) GitHub() (owner, name string, ok bool) {
	var host, p string
	if u, err := url.Parse(r.URL); err == nil && u.Host != "" {
		host, p = u.Hostname(), u.Path
	} else if m := scp.FindStringSubmatch(r.URL); m != nil {
		host, p = m[1], m[2]
	}
	switch strings.ToLower(host) {
	case "github.com", "www.github.com", "ssh.github.com":
	default:
		return "", "", false
	}
	owner, name, ok = strings.Cut(strings.TrimSuffix(strings.Trim(p, "/"), ".git"), "/")
	return owner, name, ok && owner != "" && name != "" && !strings.Contains(name, "/")
}

// Fetch updates what is known of the remote. It never pulls or merges.
func Fetch(ctx context.Context, dir string, r Remote) error {
	_, err := git(ctx, dir, fetchTime, "fetch", "--quiet", "--", r.Name)
	return err
}

// Short is the usual short form of a commit.
func Short(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}
