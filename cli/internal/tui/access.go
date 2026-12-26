package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

// listing is a list of things of one kind, read with one request.
type listing[T any] struct {
	listPage
	name  string
	all   []T
	fetch func(context.Context, *cactus.Client) ([]T, error)
	row   func(T) row
	acts  func(one T, ok bool) []action
}

func (p *listing[T]) title() string        { return p.name }
func (p *listing[T]) every() time.Duration { return 30 * time.Second }
func (p *listing[T]) read() func(context.Context) (any, error) {
	cl, ask := p.cl, p.fetch
	return func(ctx context.Context) (any, error) { return ask(ctx, cl) }
}

func (p *listing[T]) take(v any) {
	p.all, p.rows = v.([]T), nil
	for i, x := range p.all {
		r := p.row(x)
		if r.id == "" {
			r.id = fmt.Sprint(i)
		}
		p.rows = append(p.rows, r)
	}
}

func (p *listing[T]) actions() []action {
	var one T
	r, ok := p.current()
	if ok {
		for _, x := range p.all {
			if p.row(x).id == r.id {
				one = x
			}
		}
	}
	return p.acts(one, ok)
}

const admin = "platform.admin"

func (a *app) newAccess() page {
	list := func(empty string, head ...string) listPage { return listPage{base{app: a}, a.newList(empty, head...)} }
	check := action{key: "a", name: "may X do Y?", run: a.checkAccess}
	return &parted{base: base{app: a}, name: "Access", parts: []page{
		&listing[cactus.User]{listPage: list("There are no users.", "NAME", "STATE", "EMAIL"), name: "Users",
			fetch: func(ctx context.Context, cl *cactus.Client) ([]cactus.User, error) { return cl.Users(ctx) },
			row: func(u cactus.User) row {
				return row{id: u.Name, cells: []string{clean(u.Name), a.active(u.DisabledAt != nil, "disabled"), clean(u.Email)}, open: func() tea.Cmd { return a.openTokens(u.Name) }}
			},
			acts: func(u cactus.User, ok bool) []action {
				no := waiting(ok, "user")
				name, off := "disable", true
				if u.DisabledAt != nil {
					name, off = "enable", false
				}
				return []action{
					{key: "enter", name: "tokens", need: admin, off: no, run: func() tea.Cmd { return a.openTokens(u.Name) }},
					{key: "n", name: "new", need: admin, run: a.newUser},
					{key: "x", name: name, need: admin, off: no, run: func() tea.Cmd {
						text := "The tokens of " + u.Name + " stop working until the account is enabled again."
						if !off {
							text = "The tokens of " + u.Name + " work again."
						}
						return a.confirm(name+" "+u.Name, text, "", a.cli("user", name, u.Name), func() tea.Cmd {
							return a.do(name+" "+u.Name, func(ctx context.Context) (string, error) {
								_, err := a.cl.DisableUser(ctx, u.Name, off)
								return u.Name + " is now " + map[bool]string{true: "disabled", false: "active"}[off], err
							}, nil)
						})
					}},
					{key: "g", name: "give a role", need: admin, off: no, run: func() tea.Cmd { return a.giveRole(u.Name, "") }},
					check,
				}
			}},
		&listing[cactus.Group]{listPage: list("There are no groups.", "NAME", "MEMBERS"), name: "Groups",
			fetch: func(ctx context.Context, cl *cactus.Client) ([]cactus.Group, error) { return cl.Groups(ctx) },
			row: func(g cactus.Group) row {
				return row{id: g.Name, cells: []string{clean(g.Name), clean(strings.Join(g.Members, ", "))}}
			},
			acts: func(g cactus.Group, ok bool) []action {
				no := waiting(ok, "group")
				empty := no
				if ok && len(g.Members) == 0 {
					empty = "it has no members"
				}
				return []action{
					{key: "n", name: "new", need: admin, run: func() tea.Cmd {
						name := ""
						return a.ask("New group", "Its members get the roles that it has.", func() string { return a.cli("group", "create", cmpOr(name, "NAME")) }, func() tea.Cmd {
							return a.do("creating "+name, func(ctx context.Context) (string, error) { return name + " created", a.cl.CreateGroup(ctx, name) }, nil)
						}, huh.NewInput().Title("Name").Value(&name).Validate(filled))
					}},
					{key: "+", name: "add", need: admin, off: no, run: func() tea.Cmd {
						who := ""
						return a.ask("Add to "+g.Name, "", func() string { return a.cli("group", "add", g.Name, cmpOr(who, "USER")) }, func() tea.Cmd {
							return a.do("adding "+who, func(ctx context.Context) (string, error) {
								return who + " is in " + g.Name, a.cl.AddMember(ctx, g.Name, who)
							}, nil)
						}, huh.NewInput().Title("User").Value(&who).Validate(filled))
					}},
					{key: "-", name: "take out", need: admin, off: empty, run: func() tea.Cmd {
						who := g.Members[0]
						return a.ask("Take out of "+g.Name, "", func() string { return a.cli("group", "remove", g.Name, who) }, func() tea.Cmd {
							return a.do("removing "+who, func(ctx context.Context) (string, error) {
								return who + " is no longer in " + g.Name, a.cl.RemoveMember(ctx, g.Name, who)
							}, nil)
						}, huh.NewSelect[string]().Title("User").Options(huh.NewOptions(g.Members...)...).Value(&who))
					}},
					{key: "g", name: "give a role", need: admin, off: no, run: func() tea.Cmd { return a.giveRole("", g.Name) }},
					{key: "x", name: "delete", need: admin, off: no, run: func() tea.Cmd {
						return a.confirm("Delete "+g.Name, "Its members lose the roles that it has. They stay.", g.Name, a.cli("group", "delete", g.Name), func() tea.Cmd {
							return a.do("deleting "+g.Name, func(ctx context.Context) (string, error) { return g.Name + " deleted", a.cl.DeleteGroup(ctx, g.Name) }, nil)
						})
					}},
					check,
				}
			}},
		&listing[cactus.Role]{listPage: list("Nobody has a role.", "WHO", "ROLE", "ON"), name: "Roles",
			fetch: func(ctx context.Context, cl *cactus.Client) ([]cactus.Role, error) { return cl.Roles(ctx) },
			row: func(r cactus.Role) row {
				return row{id: r.ID, cells: []string{clean(whose(r)), clean(r.Role), clean(cmpOr(r.On, "everything"))}}
			},
			acts: func(r cactus.Role, ok bool) []action {
				return []action{
					{key: "n", name: "give", need: admin, run: func() tea.Cmd { return a.giveRole("", "") }},
					{key: "x", name: "take back", need: admin, off: waiting(ok, "role"), run: func() tea.Cmd {
						return a.confirm("Take back a role", fmt.Sprintf("%s is no longer %s on %s.", whose(r), r.Role, cmpOr(r.On, "everything")), "", a.cli("role", "remove", r.ID), func() tea.Cmd {
							return a.do("taking it back", func(ctx context.Context) (string, error) {
								return "the role was taken back", a.cl.RemoveRole(ctx, r.ID)
							}, nil)
						})
					}},
					check,
				}
			}},
		&listing[cactus.Token]{listPage: list("There are no tokens for programs.", "NAME", "STATE", "PREFIX", "SCOPES", "EXPIRES"), name: "API tokens",
			fetch: func(ctx context.Context, cl *cactus.Client) ([]cactus.Token, error) { return cl.ListTokens(ctx) },
			row: func(t cactus.Token) row {
				return row{id: t.ID, cells: []string{clean(t.Name), a.active(t.Revoked, "revoked"), clean(t.Prefix) + "...", clean(strings.Join(t.Scopes, ", ")), clean(cmpOr(t.ExpiresAt, "never"))}}
			},
			acts: func(t cactus.Token, ok bool) []action {
				off := waiting(ok, "token")
				if t.Revoked {
					off = "it is revoked"
				}
				return []action{
					{key: "n", name: "new", need: admin, run: a.newToken},
					{key: "x", name: "revoke", need: admin, off: off, run: func() tea.Cmd {
						return a.confirm("Revoke "+t.Name, "What uses this token stops working at once.", "", a.cli("token", "revoke", t.ID), func() tea.Cmd {
							return a.do("revoking "+t.Name, func(ctx context.Context) (string, error) { return t.Name + " revoked", a.cl.RevokeToken(ctx, t.ID) }, nil)
						})
					}},
					check,
				}
			}},
		a.personalTokens("", "My tokens"),
	}}
}

func whose(r cactus.Role) string {
	if r.Group != "" {
		return "group " + r.Group
	}
	return "user " + r.User
}

func (a *app) active(off bool, word string) string {
	if off {
		return a.st.state(word)
	}
	return a.st.state("active")
}

func (a *app) openTokens(user string) tea.Cmd {
	return a.open("tokens of "+user, a.personalTokens(user, "Tokens"))
}

// personalTokens lists those of a user, or your own.
func (a *app) personalTokens(user, title string) page {
	who, command := cmpOr(user, "you"), []string{"me"}
	if user != "" {
		command = []string{"user"}
	}
	args := func(name string, rest ...string) string {
		out := append(slices.Clone(command), name)
		if user != "" {
			out = append(out, user)
		}
		return a.cli(append(out, rest...)...)
	}
	return &listing[cactus.PersonalToken]{listPage: listPage{base{app: a}, a.newList("There are no tokens.", "NAME", "STATE", "PREFIX", "ID")}, name: title,
		fetch: func(ctx context.Context, cl *cactus.Client) ([]cactus.PersonalToken, error) {
			return cl.PersonalTokens(ctx, user)
		},
		row: func(t cactus.PersonalToken) row {
			return row{id: t.ID, cells: []string{clean(t.Name), a.active(t.Revoked, "revoked"), clean(t.Prefix) + "...", clean(t.ID)}}
		},
		acts: func(t cactus.PersonalToken, ok bool) []action {
			off := waiting(ok, "token")
			if t.Revoked {
				off = "it is revoked"
			}
			return []action{
				{key: "n", name: "new", run: func() tea.Cmd {
					name, expires := "token", ""
					return a.ask("New token for "+who, "It can do what "+who+" can do.", func() string {
						return args("token", append([]string{"--name", name}, lifetime(expires)...)...)
					}, func() tea.Cmd {
						return a.secret(func(ctx context.Context) (string, error) {
							t, err := a.cl.CreatePersonalToken(ctx, user, name, expires)
							return t.Token, err
						})
					}, huh.NewInput().Title("What it is for").Value(&name).Validate(filled), expiry(&expires))
				}},
				{key: "x", name: "revoke", off: off, run: func() tea.Cmd {
					return a.confirm("Revoke "+t.Name, "What uses this token stops working at once.", "", args("revoke", t.ID), func() tea.Cmd {
						return a.do("revoking "+t.Name, func(ctx context.Context) (string, error) {
							return t.Name + " revoked", a.cl.RevokePersonalToken(ctx, user, t.ID)
						}, nil)
					})
				}},
			}
		}}
}

func lifetime(s string) []string {
	if s == "" {
		return nil
	}
	return []string{"--expires-in", s}
}

func expiry(into *string) huh.Field {
	return huh.NewInput().Title("Expires in").Description("such as 720h; empty for never").Value(into).Validate(func(s string) error {
		if s == "" {
			return nil
		}
		if d, err := time.ParseDuration(s); err != nil || d <= 0 {
			return fmt.Errorf("write a duration such as 720h")
		}
		return nil
	})
}

// secret makes a token and shows it once. It is written nowhere.
func (a *app) secret(create func(context.Context) (string, error)) tea.Cmd {
	return fetch(a, "creating the token", create, func(token string) tea.Cmd {
		return tea.Batch(a.tell("Your new token", "It is shown only now, and kept nowhere:\n\n"+clean(token)), a.load())
	})
}

func (a *app) newUser() tea.Cmd {
	name, email := "", ""
	return a.ask("New user", "A user has no rights until you give a role.", func() string {
		args := []string{"user", "create", cmpOr(name, "NAME")}
		if email != "" {
			args = append(args, "--email", email)
		}
		return a.cli(args...)
	}, func() tea.Cmd {
		return a.do("creating "+name, func(ctx context.Context) (string, error) {
			return name + " created; g gives a role, and enter a token", a.cl.CreateUser(ctx, name, email)
		}, nil)
	}, huh.NewInput().Title("Name").Value(&name).Validate(filled), huh.NewInput().Title("Email").Description("optional").Value(&email))
}

func (a *app) newToken() tea.Cmd {
	in := cactus.TokenRequest{Scopes: []string{"deploy"}}
	project := ""
	return a.ask("New token for a program", "", func() string {
		args := []string{"token", "create", "--name", cmpOr(in.Name, "NAME"), "--scopes", strings.Join(in.Scopes, ",")}
		if project != "" {
			args = append(args, "--project", project)
		}
		return a.cli(append(args, lifetime(in.ExpiresIn)...)...)
	}, func() tea.Cmd {
		return a.secret(func(ctx context.Context) (string, error) {
			if project != "" {
				all, err := a.cl.ListProjects(ctx)
				if err != nil {
					return "", err
				}
				i := slices.IndexFunc(all, func(p cactus.Project) bool { return p.Name == project || p.ID == project })
				if i < 0 {
					return "", fmt.Errorf("there is no project %s", project)
				}
				in.Project = all[i].ID
			}
			t, err := a.cl.CreateToken(ctx, in)
			return t.Secret, err
		})
	}, huh.NewInput().Title("What it is for").Value(&in.Name).Validate(filled),
		huh.NewMultiSelect[string]().Title("It may").Description("space selects").Options(huh.NewOptions("deploy", "logs", "invoke", "admin")...).Value(&in.Scopes).Validate(func(s []string) error {
			if len(s) == 0 {
				return fmt.Errorf("choose at least one")
			}
			return nil
		}),
		huh.NewInput().Title("Only for this project").Description("empty for all").Value(&project), expiry(&in.ExpiresIn))
}

func (a *app) giveRole(user, group string) tea.Cmd {
	r := cactus.Role{User: user, Group: group}
	kind, who := "user", cmpOr(user, group)
	if group != "" {
		kind = "group"
	}
	var fields []huh.Field
	if who == "" {
		fields = append(fields, huh.NewSelect[string]().Title("To a").Options(huh.NewOptions("user", "group")...).Value(&kind),
			huh.NewInput().Title("Name").Value(&who).Validate(filled))
	}
	fields = append(fields, huh.NewInput().Title("Role").Suggestions([]string{"viewer", "invoker", "logReader", "deployer", "owner"}).Description("viewer, invoker, logReader, deployer or owner").Value(&r.Role).Validate(filled),
		huh.NewInput().Title("On").Description("a project or a pattern such as web/*; empty for everything").Value(&r.On))
	return a.ask("Give a role", "", func() string {
		args := []string{"role", "give", "--" + kind, cmpOr(who, "NAME"), cmpOr(r.Role, "ROLE")}
		if r.On != "" {
			args = append(args, r.On)
		}
		return a.cli(args...)
	}, func() tea.Cmd {
		r.User, r.Group = who, ""
		if kind == "group" {
			r.User, r.Group = "", who
		}
		return a.do("giving the role", func(ctx context.Context) (string, error) {
			_, err := a.cl.GiveRole(ctx, r)
			return who + " is " + r.Role + " on " + cmpOr(r.On, "everything"), err
		}, nil)
	}, fields...)
}

// checkAccess answers whether someone may do something, and why.
func (a *app) checkAccess() tea.Cmd {
	q := cactus.Question{User: a.me.User}
	return a.ask("May X do Y?", "", func() string {
		args := []string{"access", "check", cmpOr(q.Action, "ACTION")}
		if q.On != "" {
			args = append(args, q.On)
		}
		if q.User != "" {
			args = append(args, "--user", q.User)
		}
		if q.As != "" {
			args = append(args, "--as", q.As)
		}
		return a.cli(args...)
	}, func() tea.Cmd {
		return fetch(a, "asking", func(ctx context.Context) (cactus.Decision, error) { return a.cl.CheckAccess(ctx, q) }, func(d cactus.Decision) tea.Cmd {
			word := "refused"
			if d.Allowed {
				word = "allowed"
			}
			return a.tell(strings.TrimSpace(cmpOr(q.User, q.As)+" "+q.Action+" "+q.On), a.st.state(word)+": "+clean(d.Reason), action{key: "a", name: "ask again", run: a.checkAccess})
		})
	}, huh.NewInput().Title("User").Description("empty when a function asks").Value(&q.User),
		huh.NewInput().Title("Function that asks").Description("as project/environment/function; usually empty").Value(&q.As),
		huh.NewInput().Title("Action").Description("such as project.deploy").Suggestions(a.me.Actions).Value(&q.Action).Validate(filled),
		huh.NewInput().Title("On").Description("a project or a function; empty for the platform").Value(&q.On))
}
