package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
	"github.com/cactus-platform/saguaro/sdk/go/profile"
)

func (a *App) loginCmd() *cobra.Command {
	var stdin bool
	c := &cobra.Command{
		Use: "login", Short: "Remember a platform and your token for it", Args: args(0, 0),
		Long: `Remember a platform and your token for it, and use it from now on.

It is kept as a profile, named with --profile or after the host. Tokens are kept
as plain text in ~/.config/cactus/config.json, which only you can read.`,
		Example: "  cactus login --api https://api.example.com\n  cactus login --profile local --api http://localhost:8080\n  cactus login --with-token < token.txt",
	}
	c.Flags().BoolVar(&stdin, "with-token", false, "read the token from stdin")
	c.RunE = func(c *cobra.Command, _ []string) error {
		cfg, path, err := a.config()
		if err != nil {
			return err
		}
		name := first(a.profile, a.Getenv("CACTUS_PROFILE"))
		api := first(a.api, cfg.Profiles[name].API, a.Getenv("CACTUS_API"))
		if api == "" && name == "" {
			api = cfg.Profiles[cfg.Current].API
		}
		api = strings.TrimRight(first(api, profile.DefaultAPI), "/")
		if err := profile.CheckAPI(api); err != nil {
			return usageErr("%v", err)
		}
		if name == "" {
			name = profileFor(cfg, api)
		}
		token, err := a.askToken(c.Context(), api, stdin)
		if err != nil {
			return err
		}
		a.used = profile.Connection{API: api}
		me, err := (&cactus.Client{BaseURL: api, Token: token}).Me(c.Context())
		if err != nil {
			return fmt.Errorf("not logged in: %w", err)
		}
		cfg.Profiles[name] = profile.Profile{API: api, Token: token}
		cfg.Current = name
		if err := cfg.Save(path); err != nil {
			return err
		}
		fmt.Fprintf(a.Out, "logged in to %s as %s (profile %s)\n", api, first(me.User, "an API token"), name)
		for _, v := range []string{"CACTUS_API", "CACTUS_TOKEN", "CACTUS_PROFILE"} {
			if a.Getenv(v) != "" {
				fmt.Fprintf(a.Err, "note: $%s is set and comes before this profile\n", v)
			}
		}
		return nil
	}
	return c
}

// profileFor names the profile of a platform: the one it has, else its host.
func profileFor(cfg *profile.Config, api string) string {
	for _, name := range slices.Sorted(maps.Keys(cfg.Profiles)) {
		if profile.SameAPI(cfg.Profiles[name].API, api) {
			return name
		}
	}
	u, _ := url.Parse(api) // it was checked
	return u.Host
}

func (a *App) askToken(ctx context.Context, api string, stdin bool) (string, error) {
	token := a.token
	switch {
	case stdin:
		b, err := io.ReadAll(io.LimitReader(a.In, 1<<16))
		if err != nil {
			return "", err
		}
		token = string(b)
	case token != "":
	case a.ReadSecret == nil:
		return "", usageErr("there is no terminal to ask for the token: use --with-token")
	default:
		fmt.Fprintf(a.Err, "Token for %s: ", api)
		s, err := a.ReadSecret(ctx)
		fmt.Fprintln(a.Err)
		if err != nil {
			return "", err
		}
		token = s
	}
	if token = strings.TrimSpace(token); token == "" {
		return "", errors.New("the token is empty")
	}
	return token, nil
}

func (a *App) logoutCmd() *cobra.Command {
	return &cobra.Command{
		Use: "logout", Short: "Forget your token for a platform", Args: args(0, 0),
		Long: "Forget your token for the current platform, or the one of --profile. The token itself stays valid: end it with cactus me revoke.",
		RunE: func(*cobra.Command, []string) error {
			return a.change(first(a.profile, a.Getenv("CACTUS_PROFILE")), func(cfg *profile.Config, name string) string {
				p := cfg.Profiles[name]
				p.Token = ""
				cfg.Profiles[name] = p
				return "logged out of " + p.API
			})
		},
	}
}

// change edits the profile name, or the current one when it is empty.
func (a *App) change(name string, edit func(cfg *profile.Config, name string) string) error {
	cfg, path, err := a.config()
	if err != nil {
		return err
	}
	name = first(name, cfg.Current)
	if name == "" {
		return errors.New("no profile is in use")
	}
	if _, ok := cfg.Profiles[name]; !ok {
		return fmt.Errorf("no profile %q: see cactus profile list", name)
	}
	said := edit(cfg, name)
	if err := cfg.Save(path); err != nil {
		return err
	}
	fmt.Fprintln(a.Out, said)
	return nil
}

func (a *App) profileCmd() *cobra.Command {
	type row struct {
		Name     string `json:"name"`
		API      string `json:"api"`
		Current  bool   `json:"current"`
		LoggedIn bool   `json:"logged_in"`
	}
	list := a.asJSON(&cobra.Command{
		Use: "list", Short: "List the platforms you logged in to", Args: args(0, 0),
		RunE: func(*cobra.Command, []string) error {
			cfg, _, err := a.config()
			if err != nil {
				return err
			}
			var all []row
			for _, name := range slices.Sorted(maps.Keys(cfg.Profiles)) {
				p := cfg.Profiles[name]
				all = append(all, row{name, p.API, name == cfg.Current, p.Token != ""})
			}
			return a.show(all, func(out output.Printer) error {
				var rows [][]any
				for _, p := range all {
					state := "logged out"
					if p.LoggedIn {
						state = "logged in"
					}
					if p.Current {
						state += ", current"
					}
					rows = append(rows, []any{p.Name, p.API, state})
				}
				return out.Table([]string{"NAME", "API", "STATE"}, rows)
			})
		},
	})
	use := &cobra.Command{
		Use: "use <name>", Short: "Use this platform from now on", Args: args(1, 1),
		RunE: func(_ *cobra.Command, pos []string) error {
			return a.change(pos[0], func(cfg *profile.Config, name string) string {
				cfg.Current = name
				return "using " + name + " at " + cfg.Profiles[name].API
			})
		},
	}
	del := &cobra.Command{
		Use: "delete <name>", Short: "Forget a platform and your token for it", Args: args(1, 1),
		RunE: func(_ *cobra.Command, pos []string) error {
			return a.change(pos[0], func(cfg *profile.Config, name string) string {
				delete(cfg.Profiles, name)
				if cfg.Current == name {
					cfg.Current = ""
				}
				return name + " deleted"
			})
		},
	}
	return parent(&cobra.Command{Use: "profile", Short: "Choose between platforms"}, list, use, del)
}
