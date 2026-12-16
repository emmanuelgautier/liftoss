// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/emmanuelgautier/liftoss/internal/apikey"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

func newAPIKeyCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "apikey", Short: "Manage workspace API keys"}

	var name string
	var scopes []string
	var expires time.Duration
	create := &cobra.Command{
		Use:   "create <workspace-slug>",
		Short: "Create an API key; the key is printed once",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := apikey.ValidateScopes(scopes); err != nil {
				return err
			}
			op, pool, err := openOperator(cmd.Context())
			if err != nil {
				return err
			}
			defer pool.Close()
			w, err := op.WorkspaceBySlug(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			g, err := apikey.New()
			if err != nil {
				return err
			}
			k := storage.APIKey{Name: name, Prefix: g.Display, Scopes: scopes, CreatedBy: "cli"}
			if expires > 0 {
				t := time.Now().Add(expires)
				k.ExpiresAt = &t
			}
			out, err := op.CreateAPIKey(cmd.Context(), w.ID, k, g.Hash)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "created key %s (%s, scopes %s). Store it now: it will not be shown again.\n",
				out.ID, out.Prefix, strings.Join(out.Scopes, ","))
			fmt.Fprintln(cmd.OutOrStdout(), g.Raw)
			return nil
		},
	}
	create.Flags().StringVar(&name, "name", "cli", "key name")
	create.Flags().StringSliceVar(&scopes, "scope", []string{apikey.ScopeRead}, "scopes: read, write, mcp (repeatable)")
	create.Flags().DurationVar(&expires, "expires-in", 0, "expiry, e.g. 2160h (0 = never)")

	listCmd := &cobra.Command{
		Use:   "list <workspace-slug>",
		Short: "List API keys",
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
			keys, err := op.ListAPIKeys(cmd.Context(), w.ID)
			if err != nil {
				return err
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tPREFIX\tNAME\tSCOPES\tEXPIRES\tREVOKED")
			for _, k := range keys {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", k.ID, k.Prefix, k.Name, strings.Join(k.Scopes, ","), fmtTime(k.ExpiresAt), fmtTime(k.RevokedAt))
			}
			return tw.Flush()
		},
	}

	revoke := &cobra.Command{
		Use:   "revoke <workspace-slug> <key-id>",
		Short: "Revoke an API key",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(args[1])
			if err != nil {
				return fmt.Errorf("invalid key id: %w", err)
			}
			op, pool, err := openOperator(cmd.Context())
			if err != nil {
				return err
			}
			defer pool.Close()
			w, err := op.WorkspaceBySlug(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return op.RevokeAPIKey(cmd.Context(), w.ID, id)
		},
	}
	cmd.AddCommand(create, listCmd, revoke)
	return cmd
}

func fmtTime(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.UTC().Format(time.RFC3339)
}
