// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"context"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/spf13/cobra"

	"github.com/emmanuelgautier/liftoss/internal/role"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// openOperator connects for an operator command (small, short-lived pool).
func openOperator(ctx context.Context) (*storage.Operator, *pgxpool.Pool, error) {
	c, err := loadConfig()
	if err != nil {
		return nil, nil, err
	}
	if err := c.ValidateStorage(); err != nil {
		return nil, nil, err
	}
	c.Storage.APIPool.MinConns = 0
	c.Storage.APIPool.MaxConns = 2
	pool, err := storage.NewPool(ctx, c.Storage.DSN, c.Storage.APIPool, "cli")
	if err != nil {
		return nil, nil, err
	}
	return storage.NewOperator(pool), pool, nil
}

func newWorkspaceCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "workspace", Short: "Manage workspaces and their members"}

	var name, owner, ownerIssuer string
	var ensure bool
	create := &cobra.Command{
		Use:   "create <slug>",
		Short: "Create a workspace",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			op, pool, err := openOperator(cmd.Context())
			if err != nil {
				return err
			}
			defer pool.Close()
			if name == "" {
				name = args[0]
			}
			var w storage.Workspace
			if ensure {
				w, err = op.EnsureWorkspace(cmd.Context(), args[0], name)
			} else {
				w, err = op.CreateWorkspace(cmd.Context(), args[0], name)
			}
			if err != nil {
				return err
			}
			if owner != "" {
				if ownerIssuer == "" {
					c, _ := loadConfig()
					ownerIssuer = c.Auth.OIDC.IssuerURL
				}
				if ownerIssuer == "" {
					return fmt.Errorf("--owner needs --owner-issuer or auth.oidc.issuer_url")
				}
				if err := op.UpsertMember(cmd.Context(), w.ID, storage.Member{Issuer: ownerIssuer, Subject: owner, Role: role.Owner}); err != nil {
					return err
				}
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\n", w.ID, w.Slug)
			return nil
		},
	}
	create.Flags().StringVar(&name, "name", "", "display name (defaults to the slug)")
	create.Flags().StringVar(&owner, "owner", "", "OIDC subject (`sub`) to make owner of the workspace")
	create.Flags().StringVar(&ownerIssuer, "owner-issuer", "", "issuer of --owner (defaults to auth.oidc.issuer_url)")
	create.Flags().BoolVar(&ensure, "if-not-exists", false, "succeed if the workspace already exists")

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List workspaces",
		RunE: func(cmd *cobra.Command, _ []string) error {
			op, pool, err := openOperator(cmd.Context())
			if err != nil {
				return err
			}
			defer pool.Close()
			ws, err := op.ListWorkspaces(cmd.Context())
			if err != nil {
				return err
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tSLUG\tNAME\tSTATUS")
			for _, w := range ws {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", w.ID, w.Slug, w.Name, w.Status)
			}
			return tw.Flush()
		},
	}

	setStatus := func(use, status, short string) *cobra.Command {
		return &cobra.Command{
			Use: use + " <slug>", Short: short, Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				op, pool, err := openOperator(cmd.Context())
				if err != nil {
					return err
				}
				defer pool.Close()
				w, err := op.WorkspaceBySlug(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				return op.SetWorkspaceStatus(cmd.Context(), w.ID, status)
			},
		}
	}

	cmd.AddCommand(create, listCmd,
		setStatus("suspend", "suspended", "Suspend a workspace (API access and collection stop)"),
		setStatus("activate", "active", "Reactivate a suspended workspace"),
		newMemberCommand())
	return cmd
}

func newMemberCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "member", Short: "Manage workspace members (OIDC identities)"}
	var issuer, displayName, roleName string
	add := &cobra.Command{
		Use:   "add <workspace-slug> <subject>",
		Short: "Add a member (or change their role). The subject is the `sub` claim of their access token.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := role.Parse(roleName)
			if err != nil {
				return err
			}
			op, pool, err := openOperator(cmd.Context())
			if err != nil {
				return err
			}
			defer pool.Close()
			if issuer == "" {
				c, _ := loadConfig()
				issuer = c.Auth.OIDC.IssuerURL
			}
			if issuer == "" {
				return fmt.Errorf("--issuer is required when auth.oidc.issuer_url is not configured")
			}
			w, err := op.WorkspaceBySlug(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return op.UpsertMember(cmd.Context(), w.ID, storage.Member{Issuer: issuer, Subject: args[1], Role: r, DisplayName: displayName})
		},
	}
	add.Flags().StringVar(&issuer, "issuer", "", "OIDC issuer (defaults to auth.oidc.issuer_url)")
	add.Flags().StringVar(&roleName, "role", string(role.Viewer), "viewer, maintainer or owner")
	add.Flags().StringVar(&displayName, "name", "", "display name shown in the UI")

	var rmIssuer string
	remove := &cobra.Command{
		Use:   "remove <workspace-slug> <subject>",
		Short: "Remove a member",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			op, pool, err := openOperator(cmd.Context())
			if err != nil {
				return err
			}
			defer pool.Close()
			if rmIssuer == "" {
				c, _ := loadConfig()
				rmIssuer = c.Auth.OIDC.IssuerURL
			}
			w, err := op.WorkspaceBySlug(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return op.RemoveMember(cmd.Context(), w.ID, rmIssuer, args[1])
		},
	}
	remove.Flags().StringVar(&rmIssuer, "issuer", "", "OIDC issuer (defaults to auth.oidc.issuer_url)")

	listCmd := &cobra.Command{
		Use:   "list <workspace-slug>",
		Short: "List members",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			op, pool, err := openOperator(cmd.Context())
			if err != nil {
				return err
			}
			defer pool.Close()
			w, err := op.WorkspaceBySlug(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			ms, err := op.ListMembers(cmd.Context(), w.ID)
			if err != nil {
				return err
			}
			tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ROLE\tSUBJECT\tISSUER\tNAME")
			for _, m := range ms {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", m.Role, m.Subject, m.Issuer, m.DisplayName)
			}
			return tw.Flush()
		},
	}
	cmd.AddCommand(add, remove, listCmd)
	return cmd
}
