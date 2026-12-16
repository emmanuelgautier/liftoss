// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/emmanuelgautier/liftoss/internal/secrets"
)

func newSecretsCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "secrets", Short: "Manage the secrets master key"}
	cmd.AddCommand(&cobra.Command{
		Use:   "genkey",
		Short: "Print a new random master key (for secrets.master_key / LIFTOSS_SECRETS__MASTER_KEY)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			k, err := secrets.GenerateKey()
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), k)
			return nil
		},
	})
	return cmd
}
