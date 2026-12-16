// SPDX-License-Identifier: AGPL-3.0-only

// Package worker is `liftoss worker`: it schedules collections and runs jobs
// from the Postgres jobs table (FOR UPDATE SKIP LOCKED, no extra queue
// service). Several workers can run side by side.
package worker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/role"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// Handler runs one job kind. sc is the job's workspace scope; returning an
// error schedules a retry with backoff.
type Handler func(ctx context.Context, sc storage.WorkspaceScope, job storage.Job) error

// ErrPermanent wraps errors that retrying cannot fix (e.g. a package that
// does not exist); the job fails without further attempts.
var ErrPermanent = errors.New("permanent failure")

// Worker runs jobs.
type Worker struct {
	cfg      config.WorkerConfig
	queue    *storage.JobQueue
	log      *slog.Logger
	id       string
	handlers map[string]Handler
	// BackfillRegistries lists the registries whose distributions get a
	// one-off backfill job.
	BackfillRegistries []string
	// NotificationRuns turns on the scheduling of digests and the
	// collection health check (see DueRuns).
	NotificationRuns bool

	mu        sync.Mutex
	lastTick  time.Time
	lastError string
}

// New builds a Worker.
func New(cfg config.WorkerConfig, queue *storage.JobQueue, log *slog.Logger) *Worker {
	host, _ := os.Hostname()
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return &Worker{cfg: cfg, queue: queue, log: log, id: host + "-" + hex.EncodeToString(b), handlers: map[string]Handler{}}
}

// Handle registers the handler of a job kind.
func (w *Worker) Handle(kind string, h Handler) { w.handlers[kind] = h }

// Run schedules and executes jobs until ctx is cancelled.
func (w *Worker) Run(ctx context.Context) error {
	w.log.Info("worker started", "worker_id", w.id, "concurrency", w.cfg.Concurrency)
	var wg sync.WaitGroup
	if w.cfg.HealthAddr != "" {
		srv := &http.Server{Addr: w.cfg.HealthAddr, Handler: http.HandlerFunc(w.healthz), ReadHeaderTimeout: 5 * time.Second}
		go func() {
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				w.log.Error("health listener", "error", err)
			}
		}()
		defer func() { _ = srv.Close() }()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		w.schedule(ctx)
	}()

	sem := make(chan struct{}, w.cfg.Concurrency)
	poll := time.NewTicker(w.cfg.PollInterval)
	defer poll.Stop()
	for {
		free := cap(sem) - len(sem)
		if free > 0 {
			jobs, err := w.queue.Claim(ctx, w.id, free, w.cfg.LockTTL)
			w.markTick(err)
			if err != nil && ctx.Err() == nil {
				w.log.Error("claim jobs", "error", err)
			}
			for _, j := range jobs {
				sem <- struct{}{}
				wg.Add(1)
				go func(j storage.Job) {
					defer wg.Done()
					defer func() { <-sem }()
					w.run(ctx, j)
				}(j)
			}
			if len(jobs) == free {
				continue // there may be more work: claim again right away
			}
		}
		select {
		case <-ctx.Done():
			wg.Wait()
			w.log.Info("worker stopped")
			return nil
		case <-poll.C:
		}
	}
}

func (w *Worker) schedule(ctx context.Context) {
	t := time.NewTicker(w.cfg.SchedulerTick)
	defer t.Stop()
	lastPrune := time.Time{}
	for {
		n, err := w.queue.EnqueueDueCollections(ctx, w.cfg.MaxAttempts, w.BackfillRegistries)
		switch {
		case err != nil && ctx.Err() == nil:
			w.log.Error("schedule collections", "error", err)
		case n > 0:
			w.log.Info("scheduled jobs", "count", n)
		}
		if w.NotificationRuns {
			for _, r := range DueRuns(time.Now()) {
				if _, err := w.queue.EnqueueNotificationRun(ctx, r.Event, r.Key); err != nil && ctx.Err() == nil {
					w.log.Error("schedule notification run", "event", r.Event, "error", err)
				}
			}
		}
		if time.Since(lastPrune) > time.Hour {
			if _, err := w.queue.PruneFinished(ctx, 7*24*time.Hour); err != nil && ctx.Err() == nil {
				w.log.Warn("prune jobs", "error", err)
			}
			lastPrune = time.Now()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (w *Worker) run(ctx context.Context, j storage.Job) {
	log := w.log.With("job_id", j.ID, "kind", j.Kind, "workspace_id", j.WorkspaceID, "attempt", j.Attempts)
	start := time.Now()
	err := w.exec(ctx, j)
	// Record the outcome even when shutting down.
	rctx := context.WithoutCancel(ctx)
	if err == nil {
		if cerr := w.queue.Complete(rctx, j.ID, w.id); cerr != nil {
			log.Error("complete job", "error", cerr)
		}
		log.Info("job done", "duration_ms", time.Since(start).Milliseconds())
		return
	}
	retryAt := time.Now().Add(retryDelay(j.Attempts))
	log.Warn("job failed", "error", err, "duration_ms", time.Since(start).Milliseconds())
	permanent := errors.Is(err, ErrPermanent)
	err = w.queue.Fail(rctx, j.ID, w.id, err.Error(), retryAt)
	if err == nil && permanent {
		err = w.queue.FailNow(rctx, j.ID, w.id)
	}
	if err != nil {
		log.Error("record job failure", "error", err)
	}
}

func (w *Worker) exec(ctx context.Context, j storage.Job) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	h, ok := w.handlers[j.Kind]
	if !ok {
		return fmt.Errorf("%w: no handler for job kind %q", ErrPermanent, j.Kind)
	}
	// The scope comes from the claimed job's workspace. The worker acts as
	// owner there: it records ownership verification and writes collected data.
	sc, err := storage.NewWorkspaceScope(j.WorkspaceID, role.Owner, "system:worker")
	if err != nil {
		return err
	}
	return h(ctx, sc, j)
}

// retryDelay is exponential: 1m, 2m, 4m… capped at 6h.
func retryDelay(attempt int) time.Duration {
	d := time.Duration(math.Pow(2, float64(max(attempt-1, 0)))) * time.Minute
	return min(d, 6*time.Hour)
}

func (w *Worker) markTick(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lastTick = time.Now()
	w.lastError = ""
	if err != nil {
		w.lastError = err.Error()
	}
}

// healthz reports unhealthy when the job loop has not polled successfully
// recently (e.g. the database is unreachable).
func (w *Worker) healthz(rw http.ResponseWriter, _ *http.Request) {
	w.mu.Lock()
	ok := !w.lastTick.IsZero() && time.Since(w.lastTick) < 3*w.cfg.PollInterval+30*time.Second && w.lastError == ""
	w.mu.Unlock()
	rw.Header().Set("Content-Type", "application/json")
	if !ok {
		rw.WriteHeader(http.StatusServiceUnavailable)
		_, _ = rw.Write([]byte(`{"status":"unavailable"}`))
		return
	}
	_, _ = rw.Write([]byte(`{"status":"ok"}`))
}
