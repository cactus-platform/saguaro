package command

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

func active(off bool, otherwise string) output.State {
	if off {
		return output.State(otherwise)
	}
	return "active"
}

func (a *App) secret(id, secret string) {
	fmt.Fprintf(a.Err, "token %s created; this is the only time its secret is shown\n", id)
	fmt.Fprintln(a.Out, secret)
}

func (a *App) tokenCmd() *cobra.Command {
	var in cactus.TokenRequest
	create := &cobra.Command{
		Use: "create", Short: "Create a token; its secret goes to stdout", Args: args(0, 0),
		Example: "  cactus token create --name ci --scopes deploy,logs --expires-in 720h",
	}
	var scopes string
	create.Flags().StringVar(&in.Name, "name", "", "what the token is for (required)")
	create.Flags().StringVar(&scopes, "scopes", "deploy", "comma separated: admin, deploy, logs, invoke")
	create.Flags().StringVar(&in.Project, "project", "", "restrict the token to one project, by id or name")
	create.Flags().StringVar(&in.ExpiresIn, "expires-in", "", "lifetime, e.g. 720h (default: never)")
	create.RunE = a.call(func(ctx context.Context, cl *cactus.Client, _ []string) error {
		if in.Name == "" {
			return usageErr("--name is required")
		}
		for _, s := range strings.Split(scopes, ",") {
			if s = strings.TrimSpace(s); s != "" {
				in.Scopes = append(in.Scopes, s)
			}
		}
		var err error
		if in.Project, err = resolve(ctx, cl, in.Project); err != nil {
			return err
		}
		t, err := cl.CreateToken(ctx, in)
		if err != nil {
			return err
		}
		a.secret(t.ID, t.Secret)
		return nil
	})
	list := a.asJSON(&cobra.Command{
		Use: "list", Short: "List tokens, without their secrets", Args: args(0, 0),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, _ []string) error {
			ts, err := cl.ListTokens(ctx)
			if err != nil {
				return err
			}
			return a.show(ts, func(out output.Printer) error {
				var rows [][]any
				for _, t := range ts {
					scope := strings.Join(t.Scopes, ",")
					if t.Project != "" {
						scope += " (project " + t.Project + ")"
					}
					rows = append(rows, []any{t.ID, active(t.Revoked, "revoked"), t.Name, t.Prefix + "...", scope})
				}
				return out.Table([]string{"ID", "STATE", "NAME", "PREFIX", "SCOPES"}, rows)
			})
		}),
	})
	revoke := &cobra.Command{
		Use: "revoke <id>", Short: "Revoke a token", Args: args(1, 1),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			if err := cl.RevokeToken(ctx, pos[0]); err != nil {
				return err
			}
			fmt.Fprintf(a.Out, "revoked %s\n", pos[0])
			return nil
		}),
	}
	return parent(&cobra.Command{Use: "token", Short: "Manage API tokens for programs (needs an admin token)"}, create, list, revoke)
}

// personal makes the commands for the tokens of a user, or of the caller.
func (a *App) personal(ofUser bool) (list, create, revoke *cobra.Command) {
	user, n := "", 0
	if ofUser {
		user, n = " <user>", 1
	}
	split := func(pos []string) (string, []string) {
		if ofUser {
			return pos[0], pos[1:]
		}
		return "", pos
	}
	list = a.asJSON(&cobra.Command{
		Use: "tokens" + user, Short: "List personal tokens", Args: args(n, n),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			who, _ := split(pos)
			ts, err := cl.PersonalTokens(ctx, who)
			if err != nil {
				return err
			}
			return a.show(ts, func(out output.Printer) error {
				var rows [][]any
				for _, t := range ts {
					rows = append(rows, []any{t.ID, active(t.Revoked, "revoked"), t.Name, t.Prefix + "..."})
				}
				return out.Table([]string{"ID", "STATE", "NAME", "PREFIX"}, rows)
			})
		}),
	})
	var name, expires string
	create = &cobra.Command{
		Use: "token" + user, Short: "Create a personal token; its secret goes to stdout", Args: args(n, n),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			who, _ := split(pos)
			t, err := cl.CreatePersonalToken(ctx, who, name, expires)
			if err != nil {
				return err
			}
			a.secret(t.ID, t.Token)
			return nil
		}),
	}
	create.Flags().StringVar(&name, "name", "token", "what the token is for")
	create.Flags().StringVar(&expires, "expires-in", "", "lifetime, e.g. 720h (default: never)")
	revoke = &cobra.Command{
		Use: "revoke" + user + " <token-id>", Short: "Revoke a personal token", Args: args(n+1, n+1),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			who, rest := split(pos)
			return cl.RevokePersonalToken(ctx, who, rest[0])
		}),
	}
	return list, create, revoke
}

func (a *App) meCmd() *cobra.Command {
	list, create, revoke := a.personal(false)
	cmd := parent(&cobra.Command{Use: "me", Short: "Show who you are, or manage your personal tokens"}, list, create, revoke)
	who := a.call(func(ctx context.Context, cl *cactus.Client, _ []string) error {
		me, err := cl.Me(ctx)
		if err != nil {
			return err
		}
		return a.show(me, func(out output.Printer) error {
			name := first(me.User, me.Function)
			if name == "" {
				name = "an API token, not a user"
			}
			fmt.Fprintln(out.W, name)
			for _, r := range me.Rights {
				fmt.Fprintf(out.W, "  %s\n", r)
			}
			return nil
		})
	})
	cmd.RunE = func(c *cobra.Command, pos []string) error {
		if len(pos) > 0 {
			return unknown(c, pos[0])
		}
		return who(c, pos)
	}
	return a.asJSON(cmd)
}

func (a *App) userCmd() *cobra.Command {
	list := a.asJSON(&cobra.Command{
		Use: "list", Short: "List users", Args: args(0, 0),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, _ []string) error {
			users, err := cl.Users(ctx)
			if err != nil {
				return err
			}
			return a.show(users, func(out output.Printer) error {
				var rows [][]any
				for _, u := range users {
					rows = append(rows, []any{u.Name, active(u.DisabledAt != nil, "disabled"), u.Email})
				}
				return out.Table([]string{"NAME", "STATE", "EMAIL"}, rows)
			})
		}),
	})
	var email string
	create := &cobra.Command{
		Use: "create <name>", Short: "Create a user", Args: args(1, 1),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			if err := cl.CreateUser(ctx, pos[0], email); err != nil {
				return err
			}
			fmt.Fprintf(a.Out, "%s created; give rights with: cactus role give --user %s <role> <project>\n", pos[0], pos[0])
			return nil
		}),
	}
	create.Flags().StringVar(&email, "email", "", "email address, for your own records")
	disable := func(use, short string, off bool) *cobra.Command {
		return &cobra.Command{
			Use: use, Short: short, Args: args(1, 1),
			RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
				u, err := cl.DisableUser(ctx, pos[0], off)
				if err != nil {
					return err
				}
				fmt.Fprintf(a.Out, "%s is %s\n", u.Name, active(off, "disabled"))
				return nil
			}),
		}
	}
	tokens, token, revoke := a.personal(true)
	return parent(&cobra.Command{Use: "user", Short: "Manage people and their tokens"}, list, create,
		disable("disable <name>", "Refuse a user at once", true), disable("enable <name>", "Let a disabled user in again", false), tokens, token, revoke)
}

func (a *App) groupCmd() *cobra.Command {
	list := a.asJSON(&cobra.Command{
		Use: "list", Short: "List groups and their members", Args: args(0, 0),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, _ []string) error {
			groups, err := cl.Groups(ctx)
			if err != nil {
				return err
			}
			return a.show(groups, func(out output.Printer) error {
				var rows [][]any
				for _, g := range groups {
					rows = append(rows, []any{g.Name, strings.Join(g.Members, ", ")})
				}
				return out.Table([]string{"NAME", "MEMBERS"}, rows)
			})
		}),
	})
	one := func(use, short string, n int, run func(ctx context.Context, cl *cactus.Client, pos []string) error) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: args(n, n), RunE: a.call(run)}
	}
	return parent(&cobra.Command{Use: "group", Short: "Manage groups"}, list,
		one("create <name>", "Create a group", 1, func(ctx context.Context, cl *cactus.Client, pos []string) error {
			return cl.CreateGroup(ctx, pos[0])
		}),
		one("delete <name>", "Delete a group", 1, func(ctx context.Context, cl *cactus.Client, pos []string) error {
			return cl.DeleteGroup(ctx, pos[0])
		}),
		one("add <group> <user>", "Add a user to a group", 2, func(ctx context.Context, cl *cactus.Client, pos []string) error {
			return cl.AddMember(ctx, pos[0], pos[1])
		}),
		one("remove <group> <user>", "Remove a user from a group", 2, func(ctx context.Context, cl *cactus.Client, pos []string) error {
			return cl.RemoveMember(ctx, pos[0], pos[1])
		}))
}

func (a *App) roleCmd() *cobra.Command {
	list := a.asJSON(&cobra.Command{
		Use: "list", Short: "List who has which role", Args: args(0, 0),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, _ []string) error {
			roles, err := cl.Roles(ctx)
			if err != nil {
				return err
			}
			return a.show(roles, func(out output.Printer) error {
				var rows [][]any
				for _, r := range roles {
					who := "user " + r.User
					if r.Group != "" {
						who = "group " + r.Group
					}
					rows = append(rows, []any{r.ID, who, r.Role, r.On})
				}
				return out.Table([]string{"ID", "WHO", "ROLE", "ON"}, rows)
			})
		}),
	})
	var in cactus.Role
	give := &cobra.Command{
		Use: "give <role> [project-or-pattern]", Short: "Give a role to a user or a group", Args: args(1, 2),
		Example: "  cactus role give --user ada viewer shop",
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			if (in.User == "") == (in.Group == "") {
				return usageErr("say who gets the role: --user or --group")
			}
			in.Role = pos[0]
			if len(pos) > 1 {
				in.On = pos[1]
			}
			r, err := cl.GiveRole(ctx, in)
			if err != nil {
				return err
			}
			on := ""
			if r.On != "" {
				on = " on " + r.On
			}
			fmt.Fprintf(a.Out, "%s%s is %s%s\n", r.User, r.Group, r.Role, on)
			return nil
		}),
	}
	give.Flags().StringVar(&in.User, "user", "", "the user who gets the role")
	give.Flags().StringVar(&in.Group, "group", "", "the group that gets the role")
	remove := &cobra.Command{
		Use: "remove <id>", Short: "Take a role back", Args: args(1, 1),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error { return cl.RemoveRole(ctx, pos[0]) }),
	}
	return parent(&cobra.Command{Use: "role", Short: "Give and take roles"}, list, give, remove)
}

func (a *App) limitCmd() *cobra.Command {
	print := func(l cactus.Limit, err error) error {
		if err != nil {
			return err
		}
		return a.show(l, func(out output.Printer) error {
			switch {
			case l.Default:
				fmt.Fprintf(out.W, "functions of %s may at most (default):\n", l.Project)
			case len(l.Allow) == 0:
				fmt.Fprintf(out.W, "functions of %s may do nothing on Cactus\n", l.Project)
			default:
				fmt.Fprintf(out.W, "functions of %s may at most:\n", l.Project)
			}
			for _, s := range l.Allow {
				fmt.Fprintf(out.W, "  %s\n", s)
			}
			return nil
		})
	}
	return parent(&cobra.Command{Use: "limit", Short: "Limit what the functions of a project may do at most"},
		a.asJSON(&cobra.Command{Use: "show <project>", Short: "Show the limit of a project", Args: args(1, 1),
			RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error { return print(cl.Limit(ctx, pos[0])) })}),
		&cobra.Command{Use: "set <project> [action@pattern]...", Short: "Replace the limit; without actions, functions may do nothing", Args: args(1, -1),
			RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
				return print(cl.SetLimit(ctx, pos[0], pos[1:]))
			})},
		&cobra.Command{Use: "reset <project>", Short: "Go back to the default limit", Args: args(1, 1),
			RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
				return print(cl.ResetLimit(ctx, pos[0]))
			})})
}

func (a *App) accessCmd() *cobra.Command {
	var q cactus.Question
	check := &cobra.Command{
		Use: "check <action> [project-or-function]", Short: "Tell whether something is allowed, and why", Args: args(1, 2),
		Example: "  cactus access check --user ada project.delete shop",
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			q.Action = pos[0]
			if len(pos) > 1 {
				q.On = pos[1]
			}
			d, err := cl.CheckAccess(ctx, q)
			if err != nil {
				return err
			}
			return a.show(d, func(out output.Printer) error {
				said := output.State("refused")
				if d.Allowed {
					said = "allowed"
				}
				_, err := fmt.Fprintf(out.W, "%s: %s\n", out.State(said), d.Reason)
				return err
			})
		}),
	}
	check.Flags().StringVar(&q.User, "user", "", "the user who asks")
	check.Flags().StringVar(&q.As, "as", "", "the function that asks, as project/environment/function")
	return parent(&cobra.Command{Use: "access", Short: "Check rights"}, a.asJSON(check))
}

func (a *App) settingsCmd() *cobra.Command {
	var project string
	var most bool
	// print tells the outcome of a change: the value that applies now, and why.
	print := func(key string, list []cactus.Setting, err error) error {
		for _, s := range list {
			switch {
			case s.Key != key || err != nil:
			case most && s.Maximum == "":
				fmt.Fprintf(a.Out, "projects may set %s to anything it can be\n", key)
			case most:
				fmt.Fprintf(a.Out, "projects may set %s to %s at most\n", key, s.Maximum)
			default:
				fmt.Fprintf(a.Out, "%s is %s (%s)\n", key, s.Value, s.From)
			}
		}
		return err
	}
	list := a.asJSON(&cobra.Command{
		Use: "list", Short: "List the settings and their values", Args: args(0, 0),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, _ []string) error {
			all, err := cl.Settings(ctx, project)
			if err != nil {
				return err
			}
			return a.show(all, func(out output.Printer) error {
				var rows [][]any
				for _, s := range all {
					from := s.From
					if s.Maximum != "" {
						from += ", at most " + s.Maximum + " in cactus.yaml"
					}
					rows = append(rows, []any{s.Key, s.Value, from, s.About})
				}
				return out.Table([]string{"KEY", "VALUE", "FROM", "ABOUT"}, rows)
			})
		}),
	})
	set := &cobra.Command{
		Use: "set <key> <value>", Short: "Change a setting", Args: args(2, 2),
		Example: "  cactus settings set telemetry.debug_keep 5m --project shop",
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			all, err := cl.SetSetting(ctx, pos[0], pos[1], project, most)
			return print(pos[0], all, err)
		}),
	}
	reset := &cobra.Command{
		Use: "reset <key>", Short: "Go back to the default", Args: args(1, 1),
		RunE: a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			all, err := cl.ResetSetting(ctx, pos[0], project, most)
			return print(pos[0], all, err)
		}),
	}
	for _, c := range []*cobra.Command{set, reset} {
		c.Flags().BoolVar(&most, "max", false, "the most that projects may ask for in cactus.yaml")
	}
	cmd := parent(&cobra.Command{Use: "settings", Short: "Change timeouts, sizes and other numbers"}, list, set, reset)
	cmd.PersistentFlags().StringVar(&project, "project", "", "name or id of a project (default: the whole platform)")
	return cmd
}
