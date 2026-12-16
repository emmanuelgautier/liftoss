// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/emmanuelgautier/liftoss/internal/connectors/all"
	"github.com/emmanuelgautier/liftoss/internal/notify"
	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/worker"
)

func newWorkerCommand() *cobra.Command {
	return &cobra.Command{
		Use:   procWorker,
		Short: "Run the collector scheduler and job runner",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			c, err := loadConfig()
			if err != nil {
				return err
			}
			if err := firstErr(c.ValidateStorage(), c.ValidateWorker()); err != nil {
				return err
			}
			log := newLogger(c.Log, os.Stdout)
			pool, err := storage.NewPool(ctx, c.Storage.DSN, c.Storage.WorkerPool, procWorker)
			if err != nil {
				return err
			}
			defer pool.Close()
			sealer, err := newSealer(c.Secrets)
			if err != nil {
				return err
			}
			w := worker.New(c.Worker, storage.NewJobQueue(pool), log)
			store := storage.NewStore(pool)
			notifier := &worker.Notifier{
				Store: store, Sealer: sealer, Log: log, BaseURL: c.API.BaseURL,
				Sender: notify.New(notify.NewClient(c.Notifications, c.Collectors.UserAgent, log)),
			}
			(&worker.Collector{
				Store: store, Set: all.New(c.Collectors, log), Sealer: sealer, Notifier: notifier, Cfg: c.Worker, Log: log,
			}).Register(w)
			return w.Run(ctx)
		},
	}
}
