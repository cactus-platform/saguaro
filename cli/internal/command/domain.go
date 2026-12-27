package command

import (
	"cmp"
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/cactus-platform/saguaro/cli/internal/ops"
	"github.com/cactus-platform/saguaro/cli/internal/output"
	cactus "github.com/cactus-platform/saguaro/sdk/go"
)

func (a *App) domainCmd() *cobra.Command {
	var id string
	cmd := parent(&cobra.Command{
		Use: "domain", Short: "Manage the domains where functions answer",
		Long: "Manage the domains where functions answer. A domain leads to one environment of a project, once a record in its DNS shows that it is yours.",
	})
	cmd.PersistentFlags().StringVar(&id, "project", "", "id or name of the project (default: the one of the directory, else of cactus project use)")
	in := func(run func(ctx context.Context, cl *cactus.Client, id string, pos []string) error) func(*cobra.Command, []string) error {
		return a.call(func(ctx context.Context, cl *cactus.Client, pos []string) error {
			id, err := a.target(ctx, cl, id, nil)
			if err != nil {
				return err
			}
			return run(ctx, cl, id, pos)
		})
	}

	list := a.asJSON(&cobra.Command{
		Use: "list", Short: "List the domains of the project", Args: args(0, 0),
		RunE: in(func(ctx context.Context, cl *cactus.Client, id string, _ []string) error {
			domains, err := cl.Domains(ctx, id)
			if err != nil {
				return err
			}
			return a.show(domains, func(out output.Printer) error {
				if len(domains) == 0 {
					fmt.Fprintln(a.Err, "the project has no domains")
				}
				var rows [][]any
				for _, d := range domains {
					state := "waits for its DNS record"
					if d.VerifiedAt != nil {
						state = "since " + ops.When(d.VerifiedAt)
					}
					rows = append(rows, []any{d.Host, d.Environment, state})
				}
				return out.Table([]string{"DOMAIN", "ENVIRONMENT", "WORKS"}, rows)
			})
		}),
	})

	var env string
	var trust bool
	add := a.asJSON(&cobra.Command{
		Use: "add <domain>", Short: "Let a domain lead to an environment, or to another one", Args: args(1, 1),
		RunE: in(func(ctx context.Context, cl *cactus.Client, id string, pos []string) error {
			d, err := cl.AddDomain(ctx, id, pos[0], cmp.Or(env, "prod"), trust)
			if err != nil {
				return err
			}
			return a.show(d, func(out output.Printer) error { return told(out, d) })
		}),
	})
	add.Flags().StringVar(&env, "env", "", "the environment (default: prod)")
	add.Flags().BoolVar(&trust, "trust", false, "skip the DNS record; only for administrators")

	verify := a.asJSON(&cobra.Command{
		Use: "verify <domain>", Short: "Check the DNS record of a domain, and open the domain", Args: args(1, 1),
		RunE: in(func(ctx context.Context, cl *cactus.Client, id string, pos []string) error {
			d, err := cl.VerifyDomain(ctx, id, pos[0])
			if err != nil {
				return err
			}
			return a.show(d, func(out output.Printer) error { return told(out, d) })
		}),
	})

	remove := &cobra.Command{
		Use: "remove <domain>", Short: "Take a domain from the project", Args: args(1, 1),
		RunE: in(func(ctx context.Context, cl *cactus.Client, id string, pos []string) error {
			if err := cl.RemoveDomain(ctx, id, pos[0]); err != nil {
				return err
			}
			fmt.Fprintf(a.Out, "%s removed\n", pos[0])
			return nil
		}),
	}
	cmd.AddCommand(list, add, verify, remove)
	return cmd
}

// told says what a domain needs next.
func told(out output.Printer, d cactus.Domain) error {
	host, environment := output.Clean(d.Host), output.Clean(d.Environment)
	if d.Record == nil {
		_, err := fmt.Fprintf(out.W, "%s leads to %s\nPoint it at Cactus in your DNS. Its certificate is up to the proxy in front of Cactus.\n", host, environment)
		return err
	}
	_, err := fmt.Fprintf(out.W, "Add this record to your DNS:\n\n  %s  %s  %s\n\nThen run cactus domain verify %s, and it leads to %s.\n",
		output.Clean(d.Record.Type), output.Clean(d.Record.Name), output.Clean(d.Record.Value), host, environment)
	return err
}
