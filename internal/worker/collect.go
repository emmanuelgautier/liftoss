// SPDX-License-Identifier: AGPL-3.0-only

package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/all"
	"github.com/emmanuelgautier/liftoss/internal/connectors/ecosystems"
	"github.com/emmanuelgautier/liftoss/internal/connectors/osv"
	"github.com/emmanuelgautier/liftoss/internal/lint"
	"github.com/emmanuelgautier/liftoss/internal/manifest"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/secrets"
	"github.com/emmanuelgautier/liftoss/internal/security"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// Collector runs collect and backfill jobs.
type Collector struct {
	Store  *storage.Store
	Set    *all.Set
	Sealer *secrets.Sealer
	// Notifier announces alerts and milestones; nil turns notifications off.
	Notifier *Notifier
	Cfg      config.WorkerConfig
	Log      *slog.Logger
	// Now is time.Now unless a test overrides it.
	Now func() time.Time
}

// BackfillRegistries are the registries with native daily history.
var BackfillRegistries = []string{string(connectors.NPM), string(connectors.PyPI), string(connectors.Crates)}

// retryAfterError is how long a failed collection waits before the
// scheduler queues it again (the job itself retries with backoff first).
const retryAfterError = time.Hour

// Register adds the collector's handlers to w.
func (c *Collector) Register(w *Worker) {
	if c.Now == nil {
		c.Now = time.Now
	}
	w.BackfillRegistries = BackfillRegistries
	w.Handle(storage.JobCollect, c.Collect)
	w.Handle(storage.JobBackfill, c.Backfill)
	if c.Notifier != nil {
		c.Notifier.Register(w)
	}
}

type distributionPayload struct {
	DistributionID uuid.UUID `json:"distribution_id"`
}

func (c *Collector) load(ctx context.Context, sc storage.WorkspaceScope, job storage.Job) (storage.Distribution, storage.Project, error) {
	var p distributionPayload
	if err := json.Unmarshal(job.Payload, &p); err != nil || p.DistributionID == uuid.Nil {
		return storage.Distribution{}, storage.Project{}, fmt.Errorf("%w: bad payload", ErrPermanent)
	}
	d, err := c.Store.GetDistribution(ctx, sc, p.DistributionID)
	if err != nil {
		return d, storage.Project{}, err
	}
	pr, err := c.Store.GetProjectByID(ctx, sc, d.ProjectID)
	return d, pr, err
}

// Collect fetches a distribution's current values and stores them.
func (c *Collector) Collect(ctx context.Context, sc storage.WorkspaceScope, job storage.Job) error {
	d, project, err := c.load(ctx, sc, job)
	if errors.Is(err, storage.ErrNotFound) {
		return nil // deleted since the job was queued
	}
	if err != nil {
		return err
	}
	if !d.Enabled {
		return nil
	}
	log := c.Log.With("distribution_id", d.ID, "registry", d.Registry)
	reg := connectors.Registry(d.Registry)
	conn := c.Set.Get(reg)
	if conn == nil {
		_ = c.Store.MarkCollected(ctx, sc, d.ID, c.next(), "no connector for "+d.Registry)
		return fmt.Errorf("%w: no connector for %s", ErrPermanent, d.Registry)
	}
	// A credential is only decrypted (and marked as used) when it will be
	// used: owner-only data is only collected for verified projects.
	var cred *connectors.Credential
	if project.Verified() {
		if cred, err = c.credential(ctx, sc, d); err != nil {
			_ = c.Store.MarkCollected(ctx, sc, d.ID, c.Now().Add(retryAfterError), "credential unavailable")
			return err
		}
	}
	target := connectors.Target{Identifier: d.Identifier, Verified: project.Verified(), HasCredential: d.CredentialID != nil}
	res, err := conn.Collect(ctx, target, cred)
	switch {
	case errors.Is(err, connectors.ErrNotFound), errors.Is(err, connectors.ErrInvalidIdentifier):
		// Not retryable: record it on the distribution and check again at
		// the normal interval (it may get published later).
		if errors.Is(err, connectors.ErrNotFound) {
			c.delisted(ctx, sc, project, d, log)
		}
		return c.Store.MarkCollected(ctx, sc, d.ID, c.next(), err.Error())
	case err != nil:
		if merr := c.Store.MarkCollected(ctx, sc, d.ID, c.Now().Add(retryAfterError), publicError(err)); merr != nil {
			log.Warn("record collection error", "error", merr)
		}
		return err
	}

	if c.Set.Ecosystems != nil && ecosystems.Supports(reg) {
		snaps, eerr := c.Set.Ecosystems.Enrich(ctx, reg, d.Identifier)
		switch {
		case eerr == nil:
			res.Snapshots = append(res.Snapshots, snaps...)
		case errors.Is(eerr, connectors.ErrNotFound):
		default:
			log.Warn("ecosyste.ms enrichment failed", "error", eerr)
		}
	}
	if reg == connectors.GitHub && res.Listing != nil {
		c.readManifest(ctx, project, res.Listing)
		c.agentData(ctx, sc, project, &res, log)
	}
	c.lookalikes(ctx, sc, project, d, &res, log)
	c.securityData(ctx, reg, d, res.Listing, log)
	if err := c.store(ctx, sc, d, res); err != nil {
		return err
	}
	if err := c.LintProject(ctx, sc, project); err != nil {
		// Lint findings are derived data: a failure must not fail the
		// collection, the next one recomputes them.
		log.Warn("listing lint failed", "error", err)
	}
	if err := c.SecureProject(ctx, sc, project); err != nil {
		log.Warn("security checks failed", "error", err)
	}
	c.announce(ctx, sc, project, d, res.Releases, log)
	if c.Notifier != nil {
		c.Notifier.AnnounceCollected(ctx, sc, project, d, len(res.Snapshots))
	}
	return c.Store.MarkCollected(ctx, sc, d.ID, c.next(), "")
}

// announce sends the project's new security alerts, milestones and releases. Like the
// derived findings, a failure never fails the collection.
func (c *Collector) announce(ctx context.Context, sc storage.WorkspaceScope, p storage.Project, d storage.Distribution, releases []connectors.Release, log *slog.Logger) {
	if c.Notifier == nil {
		return
	}
	if err := c.Notifier.AnnounceSecurityAlerts(ctx, sc, p); err != nil {
		log.Warn("announce security alerts failed", "error", err)
	}
	if err := c.Notifier.AnnounceMilestones(ctx, sc, p); err != nil {
		log.Warn("announce milestones failed", "error", err)
	}
	if err := c.Notifier.AnnounceReleases(ctx, sc, p, d, releases); err != nil {
		log.Warn("announce releases failed", "error", err)
	}
}

// securityData adds the OSV and Scorecard results the security rules use
// to a collected listing. Both are optional enrichments: a failure is
// logged and leaves the data out (shown as unavailable), never fails the
// collection.
func (c *Collector) securityData(ctx context.Context, reg connectors.Registry, d storage.Distribution, l *connectors.Listing, log *slog.Logger) {
	if l == nil {
		return
	}
	if c.Set.Scorecard != nil && reg == connectors.GitHub {
		sc, err := c.Set.Scorecard.Get(ctx, d.Identifier)
		switch {
		case err == nil:
			if l.Security == nil {
				l.Security = &connectors.Security{}
			}
			l.Security.Scorecard = sc
		case errors.Is(err, connectors.ErrNotFound): // not scanned by Scorecard
		default:
			log.Warn("scorecard lookup failed", "error", err)
		}
	}
	if _, ok := osv.Ecosystem(reg); !ok || c.Set.OSV == nil || l.LatestVersion == "" {
		return
	}
	if l.Security == nil {
		l.Security = &connectors.Security{}
	}
	// The most downloaded versions first, so the bounded query covers most
	// downloads.
	versions := make([]string, 0, len(l.Security.VersionDownloads))
	for v := range l.Security.VersionDownloads {
		versions = append(versions, v)
	}
	sort.Slice(versions, func(i, j int) bool {
		a, b := l.Security.VersionDownloads[versions[i]], l.Security.VersionDownloads[versions[j]]
		return a > b || a == b && versions[i] < versions[j]
	})
	name := d.Identifier
	if l.Name != "" {
		name = l.Name
	}
	res, err := c.Set.OSV.Check(ctx, reg, name, l.LatestVersion, versions)
	if err != nil {
		log.Warn("OSV lookup failed", "error", err)
		return
	}
	l.Security.OSV = res
}

// readManifest stores the listing section of the repository's
// .liftoss.yaml in the GitHub listing (extra.manifest_listing): it is the
// reference listing rules compare registries with.
func (c *Collector) readManifest(ctx context.Context, p storage.Project, l *connectors.Listing) {
	if l.Extra == nil {
		l.Extra = map[string]any{}
	}
	b, err := c.Set.GitHub.ReadFile(ctx, p.RepoOwner+"/"+p.RepoName, manifest.FileName)
	if err != nil {
		if !errors.Is(err, connectors.ErrNotFound) {
			c.Log.Warn("read manifest", "project_id", p.ID, "error", err)
		}
		return
	}
	m, issues, err := manifest.Parse(b)
	switch {
	case err != nil:
		l.Extra["manifest_error"] = err.Error()
	case len(issues) > 0:
		l.Extra["manifest_error"] = issues[0].String()
	default:
		if m.Listing != nil {
			l.Extra["manifest_listing"] = m.Listing
		}
		if m.Reach != nil {
			l.Extra["manifest_reach"] = m.Reach
		}
		if m.MCP != nil {
			c.readMCPManifest(ctx, p.RepoOwner+"/"+p.RepoName, m.MCP, l)
		}
	}
}

// LintProject runs the listing rules on the latest listings of a project
// and syncs the lint findings.
func (c *Collector) LintProject(ctx context.Context, sc storage.WorkspaceScope, p storage.Project) error {
	ds, err := c.Store.ListDistributions(ctx, sc, p.ID)
	if err != nil {
		return err
	}
	ls, err := c.Store.LatestListings(ctx, sc, p.ID)
	if err != nil {
		return err
	}
	in, ids := lint.FromStored(p.RepoOwner+"/"+p.RepoName, ds, ls)
	var out []storage.FindingInput
	for _, f := range lint.Listings(in) {
		id := ids[f.Registry+"\x00"+f.Identifier]
		out = append(out, storage.FindingInput{DistributionID: &id, Rule: f.Rule, Severity: f.Severity.FindingSeverity(),
			Title: f.Message, Detail: f, Fingerprint: f.Fingerprint()})
	}
	return c.syncFindings(ctx, sc, p, "lint", out)
}

// syncFindings records a check run and tells webhooks what it opened and
// resolved.
func (c *Collector) syncFindings(ctx context.Context, sc storage.WorkspaceScope, p storage.Project, category string, out []storage.FindingInput) error {
	res, err := c.Store.SyncFindingsDiff(ctx, sc, p.ID, category, out)
	if err != nil {
		return err
	}
	if c.Notifier != nil {
		c.Notifier.AnnounceFindingChanges(ctx, sc, p, res)
	}
	return nil
}

// securityWindow is how far back the security rules look for changes (a
// new maintainer, a re-pointed tag, a signed image before an unsigned one).
const securityWindow = 30 * 24 * time.Hour

// SecureProject runs the security rules on the latest listings of a
// project (with their recent history) and syncs the security findings.
func (c *Collector) SecureProject(ctx context.Context, sc storage.WorkspaceScope, p storage.Project) error {
	ds, err := c.Store.ListDistributions(ctx, sc, p.ID)
	if err != nil {
		return err
	}
	in := security.Input{Repo: p.RepoOwner + "/" + p.RepoName}
	ids := map[string]uuid.UUID{}
	since := c.Now().Add(-securityWindow)
	for _, d := range ds {
		if !d.Enabled {
			continue
		}
		hist, err := c.Store.ListingHistory(ctx, sc, d.ID, since)
		if err != nil {
			return err
		}
		if len(hist) == 0 {
			continue
		}
		var ls []connectors.Listing
		for _, h := range hist {
			var l connectors.Listing
			if json.Unmarshal(h.Data, &l) == nil {
				ls = append(ls, l)
			}
		}
		if len(ls) == 0 {
			continue
		}
		in.Listings = append(in.Listings, security.Listing{Registry: d.Registry, Identifier: d.Identifier,
			Current: ls[len(ls)-1], History: ls[:len(ls)-1]})
		ids[d.Registry+"\x00"+d.Identifier] = d.ID
	}
	var out []storage.FindingInput
	for _, f := range security.Check(in) {
		id := ids[f.Registry+"\x00"+f.Identifier]
		out = append(out, storage.FindingInput{DistributionID: &id, Rule: f.Rule, Severity: f.Severity, Title: f.Title,
			Detail: f, Fingerprint: f.Fingerprint()})
	}
	return c.syncFindings(ctx, sc, p, "security", out)
}

func (c *Collector) store(ctx context.Context, sc storage.WorkspaceScope, d storage.Distribution, res connectors.Result) error {
	if err := c.Store.InsertSnapshots(ctx, sc, d.ID, res.Snapshots); err != nil {
		return fmt.Errorf("store snapshots: %w", err)
	}
	for m, points := range res.Daily {
		if err := c.Store.UpsertNativeDaily(ctx, sc, d.ID, m, points); err != nil {
			return fmt.Errorf("store daily %s: %w", m, err)
		}
	}
	for m, points := range res.Breakdowns {
		if err := c.Store.UpsertBreakdown(ctx, sc, d.ID, m, points); err != nil {
			return fmt.Errorf("store breakdown %s: %w", m, err)
		}
	}
	// Derive daily values of cumulative counters. Looking back a week
	// re-derives days whose later snapshot arrived late.
	since := connectors.Day(c.Now()).AddDate(0, 0, -7)
	seen := map[string]bool{}
	for _, s := range res.Snapshots {
		daily, ok := metric.Derived[s.Metric]
		if !ok || seen[s.Metric] || s.Source == ecosystems.SourceName {
			continue
		}
		seen[s.Metric] = true
		if err := c.Store.DeriveDaily(ctx, sc, d.ID, s.Metric, daily, since); err != nil {
			return fmt.Errorf("derive daily %s: %w", daily, err)
		}
	}
	l := res.Listing
	if l == nil {
		l = &connectors.Listing{}
	}
	l.Notes = res.Notes
	if _, err := c.Store.RecordListing(ctx, sc, d.ID, l.LatestVersion, l.LatestVersionAt, l); err != nil {
		return fmt.Errorf("store listing: %w", err)
	}
	events := make([]storage.Event, 0, len(res.Releases))
	for _, r := range res.Releases {
		events = append(events, storage.Event{OccurredAt: r.PublishedAt, Title: r.Title, Version: r.Version, URL: r.URL})
	}
	if err := c.Store.UpsertReleases(ctx, sc, d.ProjectID, d.ID, d.Registry, events); err != nil {
		return fmt.Errorf("store releases: %w", err)
	}
	return nil
}

// Backfill fetches a distribution's native daily history once.
func (c *Collector) Backfill(ctx context.Context, sc storage.WorkspaceScope, job storage.Job) error {
	d, _, err := c.load(ctx, sc, job)
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	bf, ok := c.Set.Get(connectors.Registry(d.Registry)).(connectors.Backfiller)
	if !ok || !d.Enabled || c.Cfg.BackfillDays == 0 {
		return c.Store.MarkBackfilled(ctx, sc, d.ID)
	}
	to := connectors.Day(c.Now()).AddDate(0, 0, -1)
	from := to.AddDate(0, 0, -(c.Cfg.BackfillDays - 1))
	series, err := bf.Backfill(ctx, connectors.Target{Identifier: d.Identifier}, from, to)
	switch {
	case errors.Is(err, connectors.ErrNotFound), errors.Is(err, connectors.ErrInvalidIdentifier):
		return c.Store.MarkBackfilled(ctx, sc, d.ID)
	case err != nil:
		return err
	}
	for m, points := range series {
		if err := c.Store.UpsertNativeDaily(ctx, sc, d.ID, m, points); err != nil {
			return err
		}
	}
	c.Log.Info("backfilled", "distribution_id", d.ID, "registry", d.Registry, "days", len(series[metric.Downloads]))
	return c.Store.MarkBackfilled(ctx, sc, d.ID)
}

// credential decrypts the distribution's credential, if any. A credential
// that was deleted or expired is skipped: collection falls back to public
// data.
func (c *Collector) credential(ctx context.Context, sc storage.WorkspaceScope, d storage.Distribution) (*connectors.Credential, error) {
	if d.CredentialID == nil || c.Sealer == nil {
		return nil, nil
	}
	meta, sealed, err := c.Store.SealedCredential(ctx, sc, *d.CredentialID)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if meta.ExpiresAt != nil && meta.ExpiresAt.Before(c.Now()) {
		c.Log.Warn("credential expired; collecting public data only", "credential_id", meta.ID)
		return nil, nil
	}
	plain, err := c.Sealer.Open(ctx, secrets.Sealed{KeyID: sealed.KeyID, WrappedKey: sealed.WrappedKey, Ciphertext: sealed.Ciphertext},
		secrets.CredentialAAD(sc.WorkspaceID().String(), meta.Kind))
	if err != nil {
		// Never include the error's details: they could hint at key material.
		return nil, errors.New("credential could not be decrypted (wrong secrets.master_key?)")
	}
	return &connectors.Credential{Kind: meta.Kind, Token: string(plain)}, nil
}

// next schedules the following collection: the interval plus up to 10%
// jitter so distributions added together do not stay in lockstep.
func (c *Collector) next() time.Time {
	iv := c.Cfg.CollectInterval
	jitter := time.Duration(rand.Int64N(int64(iv/10) + 1)) //nolint:gosec // scheduling jitter, not security
	return c.Now().Add(iv + jitter)
}

// publicError is what is stored in distributions.last_error (shown in the
// UI). Connector errors never contain secrets: httpx strips query strings
// from URLs and tokens only travel in headers.
func publicError(err error) string {
	s := err.Error()
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}
