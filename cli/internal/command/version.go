package command

import (
	"fmt"
	"runtime"
	"runtime/debug"

	"github.com/spf13/cobra"

	"github.com/cactus-platform/saguaro/cli/internal/output"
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

func (a *App) versionCmd() *cobra.Command {
	return a.asJSON(&cobra.Command{
		Use: "version", Short: "Show the version of this program", Args: args(0, 0),
		RunE: func(*cobra.Command, []string) error {
			return a.show(version(), func(p output.Printer) error {
				_, err := fmt.Fprintln(p.W, version())
				return err
			})
		},
	})
}
