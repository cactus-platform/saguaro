package command

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/spf13/cobra"

	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// Version and Commit are set when a release is built.
var Version, Commit string

type build struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Go      string `json:"go"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

func (b build) String() string {
	return fmt.Sprintf("cactus %s (%s, %s, %s/%s)", b.Version, b.Commit, b.Go, b.OS, b.Arch)
}

func version() build {
	b := build{first(Version, "dev"), Commit, runtime.Version(), runtime.GOOS, runtime.GOARCH}
	if info, ok := debug.ReadBuildInfo(); ok && b.Commit == "" {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				b.Commit = s.Value
			}
		}
	}
	b.Commit = first(b.Commit, "unknown commit")
	return b
}

// everything is what "cactus version" shows.
type everything struct {
	build
	SDK      string       `json:"sdk"`
	Graft    string       `json:"graft,omitempty"`
	Platform platformInfo `json:"platform"`
}

type platformInfo struct {
	API         string `json:"api,omitempty"`
	Version     string `json:"version,omitempty"`
	Recommended string `json:"recommended,omitempty"`
	Problem     string `json:"problem,omitempty"`
}

func (p platformInfo) String() string {
	switch {
	case p.API == "":
		return "platform unknown: " + p.Problem
	case p.Problem != "":
		return "platform at " + p.API + " " + p.Problem
	}
	s := "platform " + p.Version + " at " + p.API
	if p.Recommended != "" {
		s += ", recommends cactus " + p.Recommended
	}
	return s
}

// askPlatform asks the platform in use. It gets 2 seconds, and no token.
func (a *App) askPlatform(ctx context.Context) platformInfo {
	cl, err := a.client()
	if err != nil {
		return platformInfo{Problem: err.Error()}
	}
	cl.Token = ""
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	p, err := cl.Platform(ctx)
	info := platformInfo{API: cl.BaseURL, Version: p.Version, Recommended: p.CLI.Recommended}
	var unreachable *url.Error
	switch {
	case errors.As(err, &unreachable) || errors.Is(err, context.DeadlineExceeded):
		info.Problem = "does not answer"
	case err != nil || p.Version == "":
		info.Problem = "does not tell its version"
	}
	return info
}

func (a *App) versionCmd() *cobra.Command {
	return a.asJSON(&cobra.Command{
		Use: "version", Short: "Show the version of this program, and of what it works with", Args: args(0, 0),
		RunE: func(c *cobra.Command, _ []string) error {
			v := everything{build: version(), SDK: cactus.Version, Graft: a.Getenv("CACTUS_GRAFT"), Platform: a.askPlatform(c.Context())}
			return a.show(v, func(p output.Printer) error {
				graft := "graft " + v.Graft
				if v.Graft == "" {
					graft = "graft is not used, so versions are installed by hand: see " + graftURL
				}
				_, err := fmt.Fprintf(p.W, "%s\nsdk %s\n%s\n%s\n", v.build, v.SDK, graft, v.Platform)
				return err
			})
		},
	})
}

const graftURL = "https://github.com/cactus-platform/graft"

// graftCmds are for the help and the completion. Graft, which starts this
// program, answers them itself: its commands.go and cmd/cactus have the originals.
func (a *App) graftCmds() []*cobra.Command {
	run := func(c *cobra.Command, _ []string) error {
		if a.Getenv("CACTUS_GRAFT") != "" {
			return usageErr("give the command first: %s", c.CommandPath())
		}
		return fmt.Errorf("the versions of cactus are managed by Graft, which is not installed: see %s", graftURL)
	}
	update := &cobra.Command{Use: "update [version | graft]", Aliases: []string{"upgrade"}, Short: "Install the latest version, or another one, and use it", RunE: run}
	update.Flags().Bool("from-api", false, "install what the platform recommends, for this platform")
	list := &cobra.Command{Use: "versions", Short: "List the installed versions, and what uses them", RunE: run}
	list.Flags().Bool("remote", false, "list all released versions")
	list.Flags().Bool("json", false, "print JSON")
	return []*cobra.Command{update, list,
		{Use: "use <version>", Short: "Use an installed version from now on", RunE: run},
		{Use: "uninstall <version>", Short: "Remove an installed version", RunE: run},
	}
}
