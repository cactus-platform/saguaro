package command

import (
	"errors"
	"maps"
	"net/url"
	"os"
	"slices"

	"github.com/spf13/cobra"

	"github.com/cactus-platform/saguaro/cli/internal/tui"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
	"github.com/cactus-platform/saguaro/sdk/go/profile"
)

func (a *App) uiCmd() *cobra.Command {
	var env string
	var platform, noMouse bool
	c := &cobra.Command{
		Use: "ui [id or name]", Short: "Open the terminal interface, over all of it", Args: args(0, 1),
		Long: `Open the terminal interface: projects, functions, stages, deployments, logs,
graphs, access and settings, on one screen.

It asks where to go, unless you name a project. Press ? for the keys and : for any
action by its name. What you choose there does not change "cactus project use".`,
		Example: "  cactus ui\n  cactus ui shop --env staging\n  cactus ui --platform",
	}
	c.Flags().StringVar(&env, "env", "", "the environment to begin with")
	c.Flags().BoolVar(&platform, "platform", false, "begin with the platform")
	c.Flags().BoolVar(&noMouse, "no-mouse", false, "leave the mouse to the terminal, to select text")
	c.RunE = func(c *cobra.Command, pos []string) error {
		if platform && len(pos) > 0 {
			return usageErr("--platform goes without a project")
		}
		if env != "" && len(pos) == 0 {
			return usageErr("--env goes with a project")
		}
		if !a.Terminal || a.ReadSecret == nil || !a.codes() {
			return errors.New("cactus ui needs a terminal; the other commands do not")
		}
		cl, err := a.client()
		if err != nil {
			return err
		}
		if a.used.Token == "" && a.used.Profile == "" && a.api == "" && a.Getenv("CACTUS_API") == "" {
			return errors.New("you are not logged in to a platform: cactus login --api https://api.example.com")
		}
		cfg, _, err := a.config()
		if err != nil {
			return err
		}
		dir, err := os.Getwd()
		if err != nil {
			return err
		}
		o := tui.Options{Client: cl, Platform: a.used.Profile, Getenv: a.Getenv, Dir: dir, Environment: env, OnPlatform: platform, Mouse: !noMouse,
			Profiles: slices.Sorted(maps.Keys(cfg.Profiles)),
			Connect: func(name string) (*cactus.Client, error) {
				p := cfg.Profiles[name]
				return &cactus.Client{BaseURL: p.API, Token: p.Token}, profile.CheckAPI(p.API)
			}}
		if o.Platform == "" {
			o.Platform = cl.BaseURL
			if u, err := url.Parse(cl.BaseURL); err == nil && u.Host != "" {
				o.Platform = u.Host
			}
		}
		if len(pos) == 1 {
			if o.Project, err = resolve(c.Context(), cl, pos[0]); err != nil {
				return err
			}
		}
		return tui.Run(c.Context(), o)
	}
	return c
}
