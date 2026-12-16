// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/pypi/bigquery"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

func newPyPIBackfillCommand() *cobra.Command {
	var workspace, project, pkg, from, to string
	var run bool
	cmd := &cobra.Command{
		Use:   "pypi-backfill",
		Short: "Fill a PyPI project's download history from the public BigQuery dataset",
		Long: `pypistats.org only keeps about 180 days of daily downloads. This command reads
older days from bigquery-public-data.pypi.file_downloads, using your own Google
service account, and stores them for days that have no value yet. It never
changes a day pypistats already provided.

Querying the dataset is billed to YOUR Google Cloud project. Without --run the
command only asks BigQuery what the query would process (a free dry run) and
prints the estimate. With --run it runs the query, refused by BigQuery if it
would bill more than collectors.pypi_bigquery.max_bytes_billed.

The numbers are counts of the dataset's downloads without the known mirror
clients: close to, but not identical with, pypistats.org's. They are stored as
"estimated".`,
		Example: `  liftoss pypi-backfill --workspace acme --project widget --from 2024-01-01
  liftoss pypi-backfill --workspace acme --project widget --from 2024-01-01 --run`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			if err := firstErr(c.ValidateStorage(), c.ValidatePyPIBigQuery()); err != nil {
				return err
			}
			return runPyPIBackfill(cmd.Context(), cmd.OutOrStdout(), c, backfillArgs{
				Workspace: workspace, Project: project, Package: pkg, From: from, To: to, Run: run,
			})
		},
	}
	cmd.Flags().StringVar(&workspace, "workspace", "", "workspace slug")
	cmd.Flags().StringVar(&project, "project", "", "project slug")
	cmd.Flags().StringVar(&pkg, "package", "", "PyPI package, when the project has several (default: its only PyPI distribution)")
	cmd.Flags().StringVar(&from, "from", "", "first day, YYYY-MM-DD (default: one year before --to)")
	cmd.Flags().StringVar(&to, "to", "", "last day, YYYY-MM-DD (default: the day before the first day pypistats provided)")
	cmd.Flags().BoolVar(&run, "run", false, "run the query (billed) instead of only estimating it")
	_ = cmd.MarkFlagRequired("workspace")
	_ = cmd.MarkFlagRequired("project")
	return cmd
}

type backfillArgs struct {
	Workspace, Project, Package, From, To string
	Run                                   bool
}

const gib = 1 << 30

func runPyPIBackfill(ctx context.Context, w io.Writer, c *config.Root, a backfillArgs) error {
	cfg := c.Collectors.PyPIBigQuery
	sa, err := bigquery.LoadServiceAccount(cfg.CredentialsFile)
	if err != nil {
		return err
	}
	op, pool, err := openOperator(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()
	ws, err := op.WorkspaceBySlug(ctx, a.Workspace)
	if err != nil {
		return fmt.Errorf("workspace %q: %w", a.Workspace, err)
	}
	ds, err := op.DistributionsOf(ctx, ws.ID, a.Project, string(connectors.PyPI))
	if err != nil {
		return fmt.Errorf("project %q: %w", a.Project, err)
	}
	dist, err := pickDistribution(ds, a.Package)
	if err != nil {
		return err
	}
	first, has, err := op.EarliestDaily(ctx, ws.ID, dist.ID, metric.Downloads)
	if err != nil {
		return err
	}
	lo, hi, err := backfillRange(a.From, a.To, first, has, time.Now())
	if err != nil {
		return err
	}

	// Its own client: the worker's allowlist never learns Google's hosts.
	hc := httpx.New(httpx.Options{
		UserAgent: c.Collectors.UserAgent, Timeout: 90 * time.Second, MaxBodyBytes: 4 << 20, MaxRetries: 1,
		AllowedHosts: bigquery.Hosts(), Logger: slog.New(slog.DiscardHandler),
	})
	bq := bigquery.New(hc, sa, cfg.ProjectID, "", "")
	fmt.Fprintf(w, "PyPI package %s, %s to %s (UTC days)\n", dist.Identifier, lo.Format(time.DateOnly), hi.Format(time.DateOnly))
	_, est, err := bq.Downloads(ctx, dist.Identifier, lo, hi, true, cfg.MaxBytesBilled)
	if err != nil {
		return err
	}
	fmt.Fprint(w, describeEstimate(est.Bytes, cfg.MaxBytesBilled, cfg.PricePerTiBUSD))
	if est.Bytes > cfg.MaxBytesBilled {
		return errors.New("the query would process more than collectors.pypi_bigquery.max_bytes_billed: choose a shorter range or raise the cap")
	}
	if !a.Run {
		fmt.Fprintln(w, "Dry run only: nothing was billed or stored. Add --run to run the query.")
		return nil
	}
	pts, _, err := bq.Downloads(ctx, dist.Identifier, lo, hi, false, cfg.MaxBytesBilled)
	if err != nil {
		return err
	}
	added, err := op.BackfillDaily(ctx, ws.ID, dist.ID, metric.Downloads, "pypi_bigquery", pts)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "BigQuery returned %d days with downloads: %d new (stored as estimated), %d already had a value and were left alone.\n",
		len(pts), added, len(pts)-added)
	return nil
}

// pickDistribution chooses the PyPI distribution to fill: the named package,
// or the project's only one.
func pickDistribution(ds []storage.Distribution, pkg string) (storage.Distribution, error) {
	switch {
	case len(ds) == 0:
		return storage.Distribution{}, errors.New("the project has no PyPI distribution")
	case pkg != "":
		for _, d := range ds {
			if strings.EqualFold(d.Identifier, pkg) {
				return d, nil
			}
		}
		return storage.Distribution{}, fmt.Errorf("the project has no PyPI distribution %q", pkg)
	case len(ds) > 1:
		return storage.Distribution{}, errors.New("the project has several PyPI distributions: choose one with --package")
	}
	return ds[0], nil
}

// backfillRange resolves --from and --to. By default the range ends the day
// before the first day that has a value (history is only added before it)
// and spans a year. A range may not reach into days that have values:
// those are left alone anyway, but asking for them would only cost money.
func backfillRange(from, to string, first time.Time, hasFirst bool, now time.Time) (time.Time, time.Time, error) {
	hi := connectors.Day(now).AddDate(0, 0, -1)
	if hasFirst {
		hi = first.AddDate(0, 0, -1)
	}
	if to != "" {
		t, err := time.Parse(time.DateOnly, to)
		if err != nil {
			return time.Time{}, time.Time{}, errors.New("--to must be YYYY-MM-DD")
		}
		hi = t
	}
	lo := hi.AddDate(0, 0, -364)
	if from != "" {
		f, err := time.Parse(time.DateOnly, from)
		if err != nil {
			return time.Time{}, time.Time{}, errors.New("--from must be YYYY-MM-DD")
		}
		lo = f
	}
	if hasFirst && !hi.Before(first) {
		hi = first.AddDate(0, 0, -1)
	}
	if lo.After(hi) {
		return time.Time{}, time.Time{}, fmt.Errorf("nothing to fill: the range %s to %s is empty (days from %s already have values)",
			lo.Format(time.DateOnly), hi.Format(time.DateOnly), first.Format(time.DateOnly))
	}
	return lo, hi, nil
}

// describeEstimate says what the query would process and cost.
func describeEstimate(bytes, capBytes int64, pricePerTiB float64) string {
	if bytes < 0 {
		return "BigQuery did not say how much the query would process.\n"
	}
	out := fmt.Sprintf("The query would process %.2f GiB (cap: %.2f GiB).\n", float64(bytes)/gib, float64(capBytes)/gib)
	if pricePerTiB > 0 {
		out += fmt.Sprintf("At %.2f USD per TiB that is about %.2f USD, before any free monthly quota. This is an estimate: check your BigQuery pricing.\n",
			pricePerTiB, float64(bytes)/(1<<40)*pricePerTiB)
	}
	return out
}
