package command

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cactus-platform/saguaro/cli/internal/gitstate"
	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// projectFile remembers the project id of a directory between deployments.
const projectFile = ".cactus-project"

func readProject(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, projectFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func writeProject(dir, id string) error {
	return os.WriteFile(filepath.Join(dir, projectFile), []byte(id+"\n"), 0o644)
}

func projectFlag(c *cobra.Command, p *string) {
	c.Flags().StringVar(p, "project", "", "id or name of the project (default: the one of the directory, else of cactus project use)")
}

func (a *App) deployCmd() *cobra.Command {
	var name, id, env string
	var follow, dry bool
	c := &cobra.Command{
		Use: "deploy [dir]", Short: "Upload a directory and follow its build", Args: args(0, 1),
		Long: `Upload a directory and follow its build.

Files such as .env are left out, since they usually hold secrets: set them with
"cactus env set" instead. Name other files to leave out in .cactusignore, which is
written like .gitignore; the line !.env sends that file anyway.`,
		Example: "  cactus deploy\n  cactus deploy --env dev\n  cactus deploy ./shop --name shop\n  cactus deploy --dry-run",
	}
	c.Flags().StringVar(&name, "name", "", "name of a new project (default: the directory name)")
	c.Flags().StringVar(&env, "env", "", "an environment that cactus.yaml declares (default: the main one)")
	c.Flags().BoolVar(&follow, "wait", true, "wait for the build to finish")
	c.Flags().BoolVar(&dry, "dry-run", false, "only list the files that would be sent, and those left out")
	c.Flags().StringVar(&id, "project", "", "id or name of the project (default: the one of the directory, else a new one)")
	upload := a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
		dir, abs, err := directory(pos)
		if err != nil {
			return err
		}
		if id, err = resolve(ctx, cl, id); err != nil {
			return err
		}
		if id == "" { // never the selected project: a new directory must not overwrite it
			id = readProject(abs)
			a.remembered = id != ""
		}
		if id == "" && name == "" {
			name = filepath.Base(abs)
		}
		if env != "" { // an older platform would ignore it, and deploy to the main one
			if has, err := cl.HasDeployments(ctx); err != nil {
				return err
			} else if !has {
				return fmt.Errorf("%s cannot deploy to a chosen environment: the platform must be upgraded", cl.BaseURL)
			}
		}
		a.progress.Start("packing " + dir)
		files, left, err := cactus.Files(abs)
		if err != nil {
			return fmt.Errorf("reading %s: %w", dir, err)
		}
		archive, err := cactus.ZipFiles(abs, files)
		if err != nil {
			return fmt.Errorf("packing %s: %w", dir, err)
		}
		if err := checkSize(len(archive)); err != nil {
			return err
		}
		a.tellSecrets(left)
		git := gitstate.Read(ctx, abs)
		a.warnUnsaved(git)
		fmt.Fprintf(a.Out, "uploading %s (%d bytes)\n", dir, len(archive))
		a.progress.Start("uploading")
		source := cactus.Source{Name: name, Project: id, Environment: env, Progress: a.progress.Bytes}
		if git != nil {
			source.Commit, source.Ref, source.Dirty = git.Commit, git.Branch, git.Changed+git.Untracked > 0
		}
		up, err := cl.Deploy(ctx, source, bytes.NewReader(archive))
		if err != nil {
			return err
		}
		p := up.Project
		if err := writeProject(abs, p.ID); err != nil {
			fmt.Fprintf(a.Err, "warning: could not remember the project id: %v\n", err)
		}
		fmt.Fprintf(a.Out, "project %s\n", p.ID)
		if !follow {
			return nil
		}
		tell := func(s string) {
			fmt.Fprintf(a.Out, "status: %s\n", a.printer().State(output.State(s)))
			a.progress.Start(s)
		}
		if up.Deployment == "" { // an older platform
			return cl.WaitReady(ctx, p.ID, 2*time.Second, tell)
		}
		d, err := cl.WaitDeployment(ctx, p.ID, up.Deployment, 2*time.Second, tell)
		if err != nil {
			return err
		}
		return a.outcome(d)
	})
	c.RunE = func(c *cobra.Command, pos []string) error {
		if dry { // needs no platform
			return a.dryRun(pos)
		}
		return upload(c, pos)
	}
	return c
}

// directory returns the directory to deploy, as given and as an absolute path.
func directory(pos []string) (dir, abs string, err error) {
	dir = "."
	if len(pos) == 1 {
		dir = pos[0]
	}
	if abs, err = filepath.Abs(dir); err != nil {
		return "", "", err
	}
	if info, err := os.Stat(abs); err != nil {
		return "", "", err
	} else if !info.IsDir() {
		return "", "", fmt.Errorf("%s is not a directory", dir)
	}
	return dir, abs, nil
}

func checkSize(n int) error {
	if n > cactus.MaxUpload {
		return fmt.Errorf("the archive has %d bytes, and the most is %d: leave files out with %s; cactus deploy --dry-run lists them", n, cactus.MaxUpload, cactus.IgnoreFile)
	}
	return nil
}

// tellSecrets names the files left out by default because they may hold secrets.
func (a *App) tellSecrets(left []cactus.Left) {
	var names []string
	for _, l := range left {
		if l.Why == cactus.LeftSecret {
			names = append(names, l.Name)
		}
	}
	if len(names) > 0 {
		fmt.Fprintf(a.Err, "left out, since they may hold secrets: %s (to send one anyway, add a line such as !.env to %s)\n", strings.Join(names, ", "), cactus.IgnoreFile)
	}
}

func (a *App) dryRun(pos []string) error {
	dir, abs, err := directory(pos)
	if err != nil {
		return err
	}
	files, left, err := cactus.Files(abs)
	if err != nil {
		return fmt.Errorf("reading %s: %w", dir, err)
	}
	archive, err := cactus.ZipFiles(abs, files)
	if err != nil {
		return fmt.Errorf("packing %s: %w", dir, err)
	}
	var rows [][]any
	for _, f := range files {
		rows = append(rows, []any{"send", f.Name, f.Size, ""})
	}
	for _, l := range left {
		rows = append(rows, []any{"leave out", l.Name, "", string(l.Why)})
	}
	if err := a.printer().Table([]string{"", "FILE", "BYTES", "WHY"}, rows); err != nil {
		return err
	}
	fmt.Fprintf(a.Err, "%d files, %d bytes packed; nothing was sent\n", len(files), len(archive))
	return checkSize(len(archive))
}

func (a *App) statusCmd() *cobra.Command {
	var id string
	var fetch bool
	c := &cobra.Command{
		Use: "status", Short: "Show the build status of the project, and the Git state of the directory", Args: args(0, 0),
		Long: `Show the build status of the project, and the Git state of the directory.

The Git state is shown in a terminal and with --json. It does not use the network
unless --fetch is given, which runs git fetch and changes no files.`,
	}
	projectFlag(c, &id)
	c.Flags().BoolVar(&fetch, "fetch", false, "run git fetch first, to know what others pushed")
	c.RunE = a.call(func(ctx context.Context, cl *cactus.Client, _ []string) error {
		id, err := a.target(ctx, cl, id, nil)
		if err != nil {
			return err
		}
		p, err := cl.Status(ctx, id)
		if err != nil {
			return err
		}
		var git *gitstate.State
		if a.Terminal || a.json || fetch {
			git = gitstate.Read(ctx, ".")
		}
		if fetch {
			switch {
			case git == nil:
				return errors.New("this directory is not in a Git repository")
			case git.Remote == nil:
				return errors.New("it is not clear which remote to fetch: set an upstream for the branch")
			}
			a.progress.Start("git fetch " + git.Remote.Name)
			if err := gitstate.Fetch(ctx, ".", *git.Remote); err != nil {
				return fmt.Errorf("git fetch: %w", err)
			}
			git = gitstate.Read(ctx, ".")
		}
		var envs []cactus.Environment
		if a.Terminal || a.json { // extra: the status does not fail without it
			envs, _ = cl.Environments(ctx, id)
		}
		type serving struct {
			Environment string             `json:"environment"`
			Deployment  *cactus.Deployment `json:"deployment"` // null when the platform does not know it
		}
		var live []serving
		for _, e := range envs {
			if kind(e.Kind) == "environment" {
				live = append(live, serving{e.Name, e.Deployment})
			}
		}
		err = a.show(struct {
			cactus.Project
			Git  *gitstate.State `json:"git,omitempty"`
			Live []serving       `json:"live,omitempty"`
		}{p, git, live}, func(out output.Printer) error {
			if err := projects(out, p); err != nil || !out.Terminal {
				return err
			}
			mine := git
			if readProject(".") != id {
				mine = nil
			}
			if err := liveBlock(out, envs, mine); err != nil || git == nil {
				return err
			}
			return gitBlock(out, git)
		})
		if err == nil && git != nil && a.Terminal && readProject(".") == id {
			if b, err := readBinding(ctx, cl, id); err == nil {
				a.checkBinding(git, b)
			}
		}
		return err
	})
	return a.asJSON(c)
}

func (a *App) unbindCmd() *cobra.Command {
	var id string
	var yes bool
	c := &cobra.Command{Use: "unbind", Short: "Remove the Git binding, so pushes no longer deploy the project", Args: args(0, 0)}
	projectFlag(c, &id)
	c.Flags().BoolVar(&yes, "yes", false, "do not ask for confirmation")
	c.RunE = a.call(func(ctx context.Context, cl *cactus.Client, _ []string) error {
		id, err := a.target(ctx, cl, id, nil)
		if err != nil {
			return err
		}
		if !yes {
			b, err := cl.Binding(ctx, id)
			if err != nil {
				return err
			}
			if err := a.confirm(ctx, fmt.Sprintf("Pushes to %s will no longer deploy the project. What it serves stays.", b), b.Owner+"/"+b.Name); err != nil {
				return err
			}
		}
		b, err := cl.Unbind(ctx, id)
		if err != nil {
			return err
		}
		fmt.Fprintf(a.Out, "no longer bound to %s\n", b)
		return nil
	})
	return c
}

func projects(out output.Printer, list ...cactus.Project) error {
	var rows [][]any
	for _, p := range list {
		rows = append(rows, []any{p.ID, p.Name, output.State(p.Status)})
	}
	return out.Table([]string{"ID", "NAME", "STATUS"}, rows)
}

func (a *App) listCmd() *cobra.Command {
	var id string
	c := &cobra.Command{Use: "list", Short: "Show the environments of the project and their functions", Args: args(0, 0)}
	projectFlag(c, &id)
	c.RunE = a.call(func(ctx context.Context, cl *cactus.Client, _ []string) error {
		id, err := a.target(ctx, cl, id, nil)
		if err != nil {
			return err
		}
		envs, err := cl.Environments(ctx, id)
		if err != nil {
			return err
		}
		return a.show(envs, func(out output.Printer) error {
			if len(envs) == 0 {
				fmt.Fprintln(a.Err, "nothing is deployed yet")
			}
			var rows [][]any
			for _, e := range envs {
				if len(e.Functions) == 0 {
					rows = append(rows, []any{e.Name, "(no functions)"})
				}
				for _, f := range e.Functions {
					rows = append(rows, []any{e.Name, f.Name, strings.Join(f.Routes, ", ")})
				}
			}
			return out.Table([]string{"ENVIRONMENT", "FUNCTION", "ROUTES"}, rows)
		})
	})
	return a.asJSON(c)
}

func (a *App) projectCmd() *cobra.Command {
	list := a.asJSON(&cobra.Command{
		Use: "list", Short: "List projects", Args: args(0, 0),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, _ []string) error {
			list, err := cl.ListProjects(ctx)
			if err != nil {
				return err
			}
			return a.show(list, func(out output.Printer) error { return projects(out, list...) })
		}),
	})
	create := &cobra.Command{
		Use: "create <name>", Short: "Create a project without code", Args: args(1, 1),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			p, err := cl.CreateProject(ctx, pos[0])
			if err != nil {
				return err
			}
			fmt.Fprintf(a.Err, "project %s created; deploy to it with: cactus deploy --project %s\n", p.Name, p.ID)
			fmt.Fprintln(a.Out, p.ID)
			return nil
		}),
	}

	var name string
	edit := &cobra.Command{Use: "edit <id or name>", Short: "Rename a project", Args: args(1, 1), Example: "  cactus project edit shop --name store"}
	edit.Flags().StringVar(&name, "name", "", "the new name (required)")
	edit.RunE = a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
		if name == "" {
			return usageErr("--name is required")
		}
		p, err := find(ctx, cl, pos[0])
		if err != nil {
			return err
		}
		if _, err := cl.RenameProject(ctx, p.ID, name); err != nil {
			return err
		}
		fmt.Fprintf(a.Out, "%s renamed to %s\n", p.Name, name)
		return nil
	})

	var yes, force bool
	del := &cobra.Command{Use: "delete <id or name>", Short: "Delete a project with everything it has", Args: args(1, 1)}
	del.Flags().BoolVar(&yes, "yes", false, "do not ask for confirmation")
	del.Flags().BoolVar(&force, "force", false, "delete even while a build is running")
	del.RunE = a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
		p, err := find(ctx, cl, pos[0])
		if err != nil {
			return err
		}
		if !yes {
			if err := a.confirm(ctx, fmt.Sprintf("This deletes %s with its functions, secrets and history, for good.", p.Name), p.Name); err != nil {
				return err
			}
		}
		if err := cl.DeleteProject(ctx, p.ID, force); err != nil {
			return err
		}
		fmt.Fprintf(a.Out, "%s deleted\n", p.Name)
		return nil
	})
	return parent(&cobra.Command{Use: "project", Short: "Manage projects"}, list, a.projectUseCmd(), create, edit, del)
}

// find returns the project with an id or a name. Both are unique, and a name
// never looks like an id.
func find(ctx context.Context, cl *cactus.Client, ref string) (cactus.Project, error) {
	list, err := cl.ListProjects(ctx)
	if err != nil {
		return cactus.Project{}, err
	}
	for _, p := range list {
		if p.ID == ref || p.Name == ref {
			return p, nil
		}
	}
	return cactus.Project{}, fmt.Errorf("no project %q", ref)
}

func (a *App) bindCmd() *cobra.Command {
	var id, provider string
	c := &cobra.Command{Use: "bind <owner>/<repo>", Short: "Bind the project to a Git repository, so pushes deploy it", Args: args(1, 1)}
	projectFlag(c, &id)
	c.Flags().StringVar(&provider, "provider", "github", "git provider")
	c.RunE = a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
		owner, repo, ok := strings.Cut(pos[0], "/")
		if !ok || owner == "" || repo == "" {
			return usageErr("usage: cactus bind <owner>/<repo>")
		}
		id, err := a.target(ctx, cl, id, nil)
		if err != nil {
			return err
		}
		if err := cl.Bind(ctx, id, provider, owner, repo); err != nil {
			return err
		}
		fmt.Fprintf(a.Out, "bound %s to %s:%s/%s\n", id, provider, owner, repo)
		fmt.Fprintf(a.Out, "store the webhook secret at %s/sync/webhook-secret (and an access token at %s/sync/token) in the secret store, then add a webhook for push and pull request events pointing at %s/api/v1/hooks/%s\n", id, id, strings.TrimRight(cl.BaseURL, "/"), provider)
		return nil
	})
	return c
}
