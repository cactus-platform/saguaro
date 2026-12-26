package command

import (
	"context"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

type completion = func(c *cobra.Command, pos []string, typed string) ([]string, cobra.ShellCompDirective)

// offer makes a completion of the names that read finds in 2 seconds. On an
// error it offers nothing: there is no place to say why.
func (a *App) offer(read func(ctx context.Context, cl *cactus.Client, c *cobra.Command) ([]string, error)) completion {
	return func(c *cobra.Command, _ []string, typed string) ([]string, cobra.ShellCompDirective) {
		ctx := c.Context()
		if ctx == nil {
			ctx = context.Background()
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		said := a.Err
		a.Err = io.Discard // remarks would end up in the line being typed
		defer func() { a.Err = said }()
		cl, err := a.client()
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		names, err := read(ctx, cl, c)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return slices.DeleteFunc(names, func(n string) bool { return !strings.HasPrefix(n, typed) }), cobra.ShellCompDirectiveNoFileComp
	}
}

func (a *App) projectNames() completion {
	return a.offer(func(ctx context.Context, cl *cactus.Client, _ *cobra.Command) ([]string, error) {
		list, err := cl.ListProjects(ctx)
		names := make([]string, len(list))
		for i, p := range list {
			names[i] = p.Name
		}
		return names, err
	})
}

func (a *App) optionProject(ctx context.Context, cl *cactus.Client, c *cobra.Command) (string, error) {
	option := ""
	if f := c.Flag("project"); f != nil {
		option = f.Value.String()
	}
	return a.target(ctx, cl, option, c.Flag("env"))
}

func (a *App) environmentNames() completion {
	return a.offer(func(ctx context.Context, cl *cactus.Client, c *cobra.Command) ([]string, error) {
		id, err := a.optionProject(ctx, cl, c)
		if err != nil {
			return nil, err
		}
		list, err := cl.Environments(ctx, id)
		names := make([]string, len(list))
		for i, e := range list {
			names[i] = e.Name
		}
		return names, err
	})
}

func (a *App) functionNames() completion {
	return a.offer(func(ctx context.Context, cl *cactus.Client, c *cobra.Command) ([]string, error) {
		id, err := a.optionProject(ctx, cl, c)
		if err != nil {
			return nil, err
		}
		list, err := cl.Functions(ctx, id, c.Flag("env").Value.String(), false)
		names := make([]string, len(list))
		for i, f := range list {
			names[i] = f.Name
		}
		return names, err
	})
}

func (a *App) variableNames() completion {
	return a.offer(func(ctx context.Context, cl *cactus.Client, c *cobra.Command) ([]string, error) {
		id, err := a.optionProject(ctx, cl, c)
		if err != nil {
			return nil, err
		}
		return cl.EnvNames(ctx, id, c.Flag("env").Value.String())
	})
}

func (a *App) profileNames(_ *cobra.Command, _ []string, typed string) ([]string, cobra.ShellCompDirective) {
	cfg, _, err := a.config()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	names := slices.Sorted(maps.Keys(cfg.Profiles))
	return slices.DeleteFunc(names, func(n string) bool { return !strings.HasPrefix(n, typed) }), cobra.ShellCompDirectiveNoFileComp
}

// upTo completes only the first n arguments.
func upTo(n int, f completion) completion {
	return func(c *cobra.Command, pos []string, typed string) ([]string, cobra.ShellCompDirective) {
		if len(pos) >= n {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return f(c, pos, typed)
	}
}

// addCompletion gives every command below root the completion of its options and
// arguments.
func (a *App) addCompletion(root *cobra.Command) {
	_ = root.RegisterFlagCompletionFunc("profile", a.profileNames)
	arguments := map[string]completion{
		"overview": upTo(1, a.projectNames()), "ui": upTo(1, a.projectNames()), "project use": upTo(1, a.projectNames()),
		"project edit": upTo(1, a.projectNames()), "project delete": upTo(1, a.projectNames()),
		"limit show": upTo(1, a.projectNames()), "limit set": upTo(1, a.projectNames()), "limit reset": upTo(1, a.projectNames()),
		"environment show": upTo(1, a.environmentNames()), "environment retire": upTo(1, a.environmentNames()),
		"promote": upTo(1, a.environmentNames()), "function show": upTo(1, a.functionNames()),
		"invoke": upTo(1, a.environmentNames()), "env diff": upTo(2, a.environmentNames()),
		"env set": upTo(1, a.variableNames()), "env unset": upTo(1, a.variableNames()),
		"profile use": upTo(1, a.profileNames), "profile delete": upTo(1, a.profileNames),
	}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if f := arguments[strings.TrimPrefix(c.CommandPath(), root.Name()+" ")]; f != nil {
			c.ValidArgsFunction = f
		}
		for name, f := range map[string]completion{"project": a.projectNames(), "env": a.environmentNames()} {
			if c.Flags().Lookup(name) != nil || c.PersistentFlags().Lookup(name) != nil {
				_ = c.RegisterFlagCompletionFunc(name, f)
			}
		}
		for _, s := range c.Commands() {
			walk(s)
		}
	}
	walk(root)
}
