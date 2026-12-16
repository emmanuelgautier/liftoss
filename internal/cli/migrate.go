// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/emmanuelgautier/liftoss/internal/storage"
)

func newMigrateCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "migrate", Short: "Manage the database schema (embedded migrations)"}
	dsn := func() (string, error) {
		c, err := loadConfig()
		if err != nil {
			return "", err
		}
		if c.Storage.DSN == "" {
			return "", fmt.Errorf("storage.dsn must be set (or LIFTOSS_STORAGE__DSN)")
		}
		return c.Storage.DSN, nil
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "up",
		Short: "Apply every pending migration",
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := dsn()
			if err != nil {
				return err
			}
			if err := storage.MigrateUp(d); err != nil {
				return err
			}
			v, _, err := storage.MigrationVersion(d)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "schema at version %d\n", v)
			return nil
		},
	})
	var steps int
	down := &cobra.Command{
		Use:   "down",
		Short: "Roll back migrations (one by default; --steps 0 rolls back everything)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := dsn()
			if err != nil {
				return err
			}
			if err := storage.MigrateDown(d, steps); err != nil {
				return err
			}
			v, _, err := storage.MigrationVersion(d)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "schema at version %d\n", v)
			return nil
		},
	}
	down.Flags().IntVar(&steps, "steps", 1, "number of migrations to roll back (0 = all)")
	cmd.AddCommand(down, &cobra.Command{
		Use:   "version",
		Short: "Print the applied schema version",
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := dsn()
			if err != nil {
				return err
			}
			v, dirty, err := storage.MigrationVersion(d)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "version %d (dirty=%v)\n", v, dirty)
			return nil
		},
	})
	return cmd
}
