// Package scheduler implements cron-based pipeline triggers with per-pipeline
// locking and dead-loop protection (decision tree D5, guardrails G4.1, G4.3).
//
// Responsibilities:
//   - Evaluate cron expressions for pipelines with schedule.enabled=true
//   - Acquire exclusive lock per pipeline before running (G4.3)
//   - Detect and remove orphan locks (stale locks from crashed processes)
//   - Track consecutive failures per pipeline; pause after threshold (G4.1)
//   - Graceful shutdown: wait for running pipelines to finish
//
// All files stay inside data/ (guardrail G2.2):
//   - data/locks/<pipeline>.lock        — active lock files
//   - data/memory/<pipeline>.failures   — consecutive failure counter
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	"github.com/rs/zerolog/log"
	"gopkg.in/yaml.v3"

	"github.com/SEU_USUARIO/ai-loop-project/internal/alerts"
	"github.com/SEU_USUARIO/ai-loop-project/internal/engine"
	"github.com/SEU_USUARIO/ai-loop-project/internal/events"
	"github.com/SEU_USUARIO/ai-loop-project/internal/observability"
	"github.com/SEU_USUARIO/ai-loop-project/pkg/config"
)

// ErrAlreadyRunning is returned by RunNow when the pipeline is locked
// by another execution (live or orphan not yet detected). The caller
// can decide whether to wait, retry, or surface the error to the user.
var ErrAlreadyRunning = errors.New("scheduler: pipeline already running")

// ErrPaused is returned by RunNow when the pipeline has been paused
// due to too many consecutive failures (G4.1). The user must manually
// clear the failure counter via the dashboard or CLI to resume.
var ErrPaused = errors.New("scheduler: pipeline paused due to consecutive failures")

// Scheduler orchestrates cron-based pipeline execution.
// It is safe for concurrent use.
type Scheduler struct {
	engine     *engine.Engine
	cfg        *config.Config
	logger     *observability.Logger
	locksDir   string // data/locks/
	memoryDir  string // data/memory/
	parser     cron.Parser
	staleDur   time.Duration // from cfg.Scheduler.LockStaleSeconds
	failLimit  int           // from cfg.Pipeline.DeadLoopFailures
	maxRunning int           // from cfg.Scheduler.MaxConcurrentPipelines

	// running tracks active pipelines for concurrency limiting and
	// graceful shutdown. Keyed by pipeline name, value is cancel func.
	running sync.Map

	// cron is the underlying scheduler. Lazy-init in Start().
	cron *cron.Cron

	// stopCh signals Start() to return.
	stopCh chan struct{}
	hub    events.Broadcaster

	alertManager *alerts.Manager // Sprint 18c: failure/pause alerts
}

// New builds a Scheduler wired to the project's engine, config and logger.
// It creates the data/locks/ directory if missing (G2.2).
func New(engine *engine.Engine, cfg *config.Config, logger *observability.Logger) (*Scheduler, error) {
	if engine == nil {
		return nil, errors.New("scheduler: engine must not be nil")
	}
	if cfg == nil {
		return nil, errors.New("scheduler: cfg must not be nil")
	}

	locksDir := filepath.Join(filepath.Dir(cfg.Logging.File), "..", "locks")
	// Use the configured memory_dir for failure counters.
	memoryDir := cfg.Paths.MemoryDir

	if err := os.MkdirAll(locksDir, 0o700); err != nil {
		return nil, fmt.Errorf("scheduler: create locks dir %q: %w", locksDir, err)
	}
	// The creation mode does not apply to an existing path; force it (G2.5/G2.8).
	// #nosec G302 -- a directory needs the traverse bit; 0600 makes it unusable. Not a secret file.
	if err := os.Chmod(locksDir, 0o700); err != nil {
		return nil, fmt.Errorf("scheduler: chmod locks dir: %w", err)
	}
	if err := os.MkdirAll(memoryDir, 0o700); err != nil {
		return nil, fmt.Errorf("scheduler: create memory dir %q: %w", memoryDir, err)
	}
	// The creation mode does not apply to an existing path; force it (G2.5/G2.8).
	// #nosec G302 -- a directory needs the traverse bit; 0600 makes it unusable. Not a secret file.
	if err := os.Chmod(memoryDir, 0o700); err != nil {
		return nil, fmt.Errorf("scheduler: chmod memory dir: %w", err)
	}

	staleDur := time.Duration(cfg.Scheduler.LockStaleSeconds) * time.Second
	if staleDur <= 0 {
		staleDur = 3600 * time.Second // default 1 hour
	}

	maxRunning := cfg.Scheduler.MaxConcurrentPipelines
	if maxRunning <= 0 {
		maxRunning = 1
	}

	failLimit := cfg.Pipeline.DeadLoopFailures
	if failLimit <= 0 {
		failLimit = 3
	}

	// Sprint 18c: initialize alert manager (nil if alerts disabled)
	alertManager := alerts.NewManager(cfg.Alerts)

	return &Scheduler{
		engine:       engine,
		cfg:          cfg,
		logger:       logger,
		locksDir:     locksDir,
		memoryDir:    memoryDir,
		parser:       cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow),
		staleDur:     staleDur,
		failLimit:    failLimit,
		maxRunning:   maxRunning,
		stopCh:       make(chan struct{}),
		hub:          events.NoopBroadcaster{},
		alertManager: alertManager,
	}, nil
}

// LoadPipelineFunc is a function that loads a pipeline by name from
// the configured pipelines directory. Injected via WithPipelineLoader
// so the scheduler stays decoupled from disk. In production this is
// engine.LoadPipeline; in tests it can be a stub.
type LoadPipelineFunc func(ctx context.Context, name string) (*engine.Pipeline, error)

// pipelineLoader is the function used to fetch pipelines. Defaults to
// a no-op that returns error; callers must set it via WithPipelineLoader.
var defaultPipelineLoader LoadPipelineFunc = func(ctx context.Context, name string) (*engine.Pipeline, error) {
	return nil, fmt.Errorf("scheduler: pipeline loader not configured for %q", name)
}

// WithPipelineLoader sets the function used by Start() to load pipeline
// definitions. Must be called before Start().
func (s *Scheduler) WithPipelineLoader(loader LoadPipelineFunc) {
	if loader != nil {
		defaultPipelineLoader = loader
	}
}

// SetHub sets the event broadcaster for real-time WebSocket updates.
// Optional: if nil, a NoopBroadcaster is used to avoid nil checks.
func (s *Scheduler) SetHub(hub events.Broadcaster) {
	if hub == nil {
		s.hub = events.NoopBroadcaster{}
		return
	}
	s.hub = hub
}

// broadcast emits an event if a hub is configured.
func (s *Scheduler) broadcast(eventType string, pipelineName string, extra map[string]any) {
	if s.hub == nil {
		return
	}
	payload := map[string]any{
		"pipeline": pipelineName,
	}
	for k, v := range extra {
		payload[k] = v
	}
	s.hub.Broadcast(eventType, payload)
}

// Start runs the scheduler loop until ctx is canceled or Stop() is called.
// It evaluates every enabled pipeline's cron expression on each minute
// tick and triggers runs when they fire. Returns nil on graceful shutdown.
//
// Start is blocking — launch it in a goroutine from main.
func (s *Scheduler) Start(ctx context.Context) error {
	if s == nil {
		return errors.New("scheduler: nil Scheduler")
	}
	if !s.cfg.Scheduler.Enabled {
		log.Info().Msg("scheduler: disabled in config, not starting")
		<-ctx.Done()
		return nil
	}

	log.Info().
		Str("timezone", s.cfg.Scheduler.Timezone).
		Int("max_concurrent", s.maxRunning).
		Int("lock_stale_seconds", int(s.staleDur.Seconds())).
		Msg("scheduler: starting")

	// Tick every minute to evaluate cron expressions.
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			s.waitRunning(ctx)
			log.Info().Msg("scheduler: stopped")
			return nil
		case <-s.stopCh:
			s.waitRunning(context.Background())
			log.Info().Msg("scheduler: stopped via Stop()")
			return nil
		case t := <-ticker.C:
			s.evaluateTick(ctx, t)
		}
	}
}

// Stop signals Start() to return and waits for running pipelines to finish.
// Safe to call multiple times.
func (s *Scheduler) Stop() {
	if s == nil {
		return
	}
	select {
	case <-s.stopCh:
		// Already stopped.
	default:
		close(s.stopCh)
	}
}

// RunNow executes a pipeline immediately, respecting the lock and
// dead-loop pause rules. Returns the pipeline result or an error
// describing why it could not run (already running, paused, etc.).
//
// The caller is responsible for passing a valid pipeline object —
// this function does not load pipelines from disk.
func (s *Scheduler) RunNow(ctx context.Context, p *engine.Pipeline) (*engine.PipelineResult, error) {
	if s == nil {
		return nil, errors.New("scheduler: nil Scheduler")
	}
	if p == nil {
		return nil, errors.New("scheduler: nil pipeline")
	}

	// G4.1: refuse to run paused pipelines.
	if s.isPaused(p.Name) {
		return nil, fmt.Errorf("%w: %s", ErrPaused, p.Name)
	}

	// Broadcast: pipeline starting
	s.broadcast("pipeline_started", p.Name, nil)

	// G4.3: acquire exclusive lock.
	release, err := s.acquireLock(p.Name)
	if err != nil {
		return nil, err
	}
	defer release()

	// Concurrency limiting.
	if !s.reserveSlot(p.Name) {
		return nil, fmt.Errorf("scheduler: max concurrent pipelines (%d) reached", s.maxRunning)
	}
	defer s.releaseSlot(p.Name)

	// Run the pipeline in a cancellable sub-context so Stop() can
	// propagate cancellation.
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	result, err := s.engine.Run(runCtx, p)
	if err != nil {
		// Broadcast: pipeline failed
		s.broadcast("pipeline_failed", p.Name, map[string]interface{}{
			"error": err.Error(),
		})

		// Pipeline failed — track for dead-loop detection.
		if trackErr := s.recordFailure(p.Name); trackErr != nil {
			log.Error().Err(trackErr).
				Str("pipeline", p.Name).
				Msg("scheduler: failed to record failure")
		}
		return result, fmt.Errorf("scheduler: pipeline %q failed: %w", p.Name, err)
	}

	// Broadcast: pipeline completed
	s.broadcast("pipeline_completed", p.Name, map[string]interface{}{
		"status":  string(result.Status),
		"outputs": result.Outputs,
	})

	// Pipeline succeeded — reset consecutive failure counter.
	if trackErr := s.recordSuccess(p.Name); trackErr != nil {
		log.Error().Err(trackErr).
			Str("pipeline", p.Name).
			Msg("scheduler: failed to record success")
	}
	return result, nil
}

// evaluateTick checks every enabled pipeline's cron schedule and
// triggers runs that fire at time t. Failures in tick evaluation are
// logged but do not stop the scheduler.
func (s *Scheduler) evaluateTick(ctx context.Context, t time.Time) {
	pipelineDir := s.cfg.Paths.PipelinesDir
	entries, err := os.ReadDir(pipelineDir)
	if err != nil {
		log.Error().Err(err).Str("dir", pipelineDir).
			Msg("scheduler: cannot read pipelines dir")
		return
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".yaml")
		path := filepath.Join(pipelineDir, entry.Name())

		p, err := engine.LoadPipeline(ctx, path)
		if err != nil {
			log.Warn().Err(err).Str("pipeline", name).
				Msg("scheduler: failed to load pipeline")
			continue
		}
		if !p.Schedule.Enabled || p.Schedule.Cron == "" {
			continue
		}
		if s.shouldFire(p.Schedule.Cron, t) {
			go func(p *engine.Pipeline) {
				// Ignore result — evaluateTick is best-effort.
				_, _ = s.RunNow(ctx, p)
			}(p)
		}
	}
}

// shouldFire returns true if the cron expression fires at time t.
// Uses the cron parser's Next() with a 1-minute window.
func (s *Scheduler) shouldFire(expr string, t time.Time) bool {
	sched, err := s.parser.Parse(expr)
	if err != nil {
		log.Error().Err(err).Str("cron", expr).
			Msg("scheduler: invalid cron expression")
		return false
	}
	// The cron fires at `t` if Next(t-1min) == t (within 1 second).
	prev := t.Add(-1 * time.Minute)
	next := sched.Next(prev)
	return next.Sub(t).Abs() < time.Second
}

// acquireLock attempts to create an exclusive lock file for the pipeline.
// Returns a release function on success, or ErrAlreadyRunning if locked.
// Implements D5: orphan lock (older than staleDur) is removed and taken over.
func (s *Scheduler) acquireLock(pipelineName string) (func(), error) {
	lockPath := s.lockPath(pipelineName)

	// Check for existing lock.
	info, err := os.Stat(lockPath)
	if err == nil {
		// Lock exists — check if it's stale (orphan).
		age := time.Since(info.ModTime())
		if age > s.staleDur {
			log.Warn().
				Str("pipeline", pipelineName).
				Dur("age", age).
				Msg("scheduler: orphan lock detected, removing")
			if rmErr := os.Remove(lockPath); rmErr != nil {
				return nil, fmt.Errorf("scheduler: remove orphan lock: %w", rmErr)
			}
			// Fall through to create new lock.
		} else {
			return nil, fmt.Errorf("%w: %s (locked for %s)", ErrAlreadyRunning, pipelineName, age)
		}
	}

	// Write our PID + timestamp atomically.
	content := fmt.Sprintf("pid=%d\ntime=%d\n", os.Getpid(), time.Now().Unix())
	if err := os.WriteFile(lockPath, []byte(content), 0o600); err != nil {
		return nil, fmt.Errorf("scheduler: create lock: %w", err)
	}
	// The creation mode does not apply to an existing path; force it (G2.5/G2.8).
	if err := os.Chmod(lockPath, 0o600); err != nil {
		return nil, fmt.Errorf("scheduler: chmod lock: %w", err)
	}

	release := func() {
		if err := os.Remove(lockPath); err != nil && !os.IsNotExist(err) {
			log.Error().Err(err).Str("lock", lockPath).
				Msg("scheduler: failed to release lock")
		}
	}
	return release, nil
}

// isPaused returns true if the pipeline has been paused due to too
// many consecutive failures (G4.1).
func (s *Scheduler) isPaused(pipelineName string) bool {
	count, err := s.readFailureCount(pipelineName)
	if err != nil {
		return false // conservative: allow run on read error
	}
	return count >= s.failLimit
}

// recordSuccess resets the consecutive failure counter.
func (s *Scheduler) recordSuccess(pipelineName string) error {
	path := s.failurePath(pipelineName)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("scheduler: remove failure counter: %w", err)
	}
	return nil
}

// ResetFailures clears the consecutive failure counter for a pipeline,
// allowing it to run again after being paused. Returns true if the
// pipeline was actually paused (counter > 0), false if it was already
// at 0. This is exposed via the API for manual intervention (G4.1).
func (s *Scheduler) ResetFailures(pipelineName string) (bool, error) {
	if s == nil {
		return false, errors.New("scheduler: nil Scheduler")
	}
	if pipelineName == "" {
		return false, errors.New("scheduler: pipelineName must not be empty")
	}

	path := s.failurePath(pipelineName)

	// Check if file exists first.
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return false, nil // already at 0
	}

	// Remove the file to reset counter.
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return false, fmt.Errorf("scheduler: reset failures: %w", err)
	}

	log.Info().
		Str("pipeline", pipelineName).
		Msg("scheduler: failure counter reset (pipeline resumed)")
	return true, nil
}

// recordFailure increments the consecutive failure counter. If it
// reaches failLimit, the pipeline is considered paused.
func (s *Scheduler) recordFailure(pipelineName string) error {
	count, _ := s.readFailureCount(pipelineName)
	count++

	path := s.failurePath(pipelineName)
	content := strconv.Itoa(count)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return fmt.Errorf("scheduler: write failure counter: %w", err)
	}
	// The creation mode does not apply to an existing path; force it (G2.5/G2.8).
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("scheduler: chmod failure counter: %w", err)
	}

	if count >= s.failLimit {
		log.Error().
			Str("pipeline", pipelineName).
			Int("failures", count).
			Msg("scheduler: pipeline paused due to consecutive failures")

		// Broadcast: pipeline paused due to failures
		s.broadcast("pipeline_paused", pipelineName, map[string]interface{}{
			"failures": count,
		})

		// Sprint 18c: send external alert (async, non-fatal)
		if s.alertManager != nil {
			s.alertManager.SendAsync(alerts.Alert{
				Pipeline:  pipelineName,
				Event:     "pipeline_paused",
				Severity:  "critical",
				Message:   fmt.Sprintf("Pipeline paused after %d consecutive failures. Manual intervention required.", count),
				Timestamp: time.Now(),
				Metadata: map[string]interface{}{
					"failures":   count,
					"fail_limit": s.failLimit,
				},
			})
		}
	}
	return nil
}

// readFailureCount reads the consecutive failure counter for a pipeline.
// Returns 0 if the file does not exist or cannot be parsed.
func (s *Scheduler) readFailureCount(pipelineName string) (int, error) {
	path := s.failurePath(pipelineName)
	// #nosec G304 -- failurePath derives from cfg.Paths.MemoryDir (boot-resolved) + pipelineName from callers gated by pipelineNameRegex or entry.Name()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0, err
	}
	return n, nil
}

// reserveSlot marks a pipeline as running for concurrency limiting.
// Returns false if the max is already reached.
func (s *Scheduler) reserveSlot(pipelineName string) bool {
	count := 0
	s.running.Range(func(_, _ any) bool {
		count++
		return true
	})
	if count >= s.maxRunning {
		return false
	}
	s.running.Store(pipelineName, struct{}{})
	return true
}

// releaseSlot frees the pipeline's concurrency slot.
func (s *Scheduler) releaseSlot(pipelineName string) {
	s.running.Delete(pipelineName)
}

// waitRunning blocks until all running pipelines finish or ctx is canceled.
func (s *Scheduler) waitRunning(ctx context.Context) {
	for {
		count := 0
		s.running.Range(func(_, _ any) bool {
			count++
			return true
		})
		if count == 0 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// lockPath returns the canonical path for a pipeline's lock file.
func (s *Scheduler) lockPath(pipelineName string) string {
	safe := filepath.Base(pipelineName)
	return filepath.Join(s.locksDir, safe+".lock")
}

// failurePath returns the canonical path for a pipeline's failure counter.
func (s *Scheduler) failurePath(pipelineName string) string {
	safe := filepath.Base(pipelineName)
	return filepath.Join(s.memoryDir, safe+".failures")
}

// NextExecution calculates the next time a cron expression will fire,
// starting from now. Returns zero time if the cron is invalid.
// This is used by the API to display "next run" in the dashboard.
func (s *Scheduler) NextExecution(cronExpr string) time.Time {
	if cronExpr == "" {
		return time.Time{}
	}
	sched, err := s.parser.Parse(cronExpr)
	if err != nil {
		log.Error().Err(err).Str("cron", cronExpr).
			Msg("scheduler: invalid cron expression in NextExecution")
		return time.Time{}
	}
	return sched.Next(time.Now())
}

// ScheduledPipeline is the summary returned by ListScheduled().
type ScheduledPipeline struct {
	Name          string    `json:"name"`
	Cron          string    `json:"cron"`
	Enabled       bool      `json:"enabled"`
	NextExecution time.Time `json:"next_execution"`
	Locked        bool      `json:"locked"`
	Paused        bool      `json:"paused"`
}

// ListScheduled returns all pipelines with schedule.enabled=true,
// including their next execution time. Used by the CronJobManager UI.
func (s *Scheduler) ListScheduled(ctx context.Context, pipelinesDir string) ([]ScheduledPipeline, error) {
	entries, err := os.ReadDir(pipelinesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []ScheduledPipeline{}, nil
		}
		return nil, fmt.Errorf("scheduler: read pipelines dir: %w", err)
	}

	var result []ScheduledPipeline
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".yaml")
		path := filepath.Join(pipelinesDir, entry.Name())

		p, err := engine.LoadPipeline(ctx, path)
		if err != nil {
			log.Warn().Err(err).Str("pipeline", name).
				Msg("scheduler: failed to load pipeline in ListScheduled")
			continue
		}

		if !p.Schedule.Enabled || p.Schedule.Cron == "" {
			continue
		}

		result = append(result, ScheduledPipeline{
			Name:          p.Name,
			Cron:          p.Schedule.Cron,
			Enabled:       p.Schedule.Enabled,
			NextExecution: s.NextExecution(p.Schedule.Cron),
			Locked:        s.isLocked(name),
			Paused:        s.isPaused(name),
		})
	}

	return result, nil
}

// isLocked reports whether the pipeline currently holds an active lock.
// Orphan locks older than staleDur are NOT considered active (D5), so a
// crashed process does not leave the pipeline permanently "Running" in
// the dashboard. Never panics (G5.1).
func (s *Scheduler) isLocked(name string) bool {
	if s == nil || name == "" {
		return false
	}
	info, err := os.Stat(s.lockPath(name))
	if err != nil {
		return false // no lock file, or unreadable → not locked
	}
	return time.Since(info.ModTime()) <= s.staleDur
}

// UpdateSchedule toggles the schedule.enabled field of a pipeline YAML file.
// Reads the file, modifies the field, and writes back. Returns error if
// the pipeline doesn't exist or can't be parsed/written.
func (s *Scheduler) UpdateSchedule(pipelineName string, enabled bool) error {
	if pipelineName == "" {
		return errors.New("scheduler: pipelineName must not be empty")
	}

	path := filepath.Join(s.cfg.Paths.PipelinesDir, pipelineName+".yaml")

	// Read existing pipeline
	p, err := engine.LoadPipeline(context.Background(), path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("scheduler: pipeline %q not found", pipelineName)
		}
		return fmt.Errorf("scheduler: load pipeline: %w", err)
	}

	// Update schedule.enabled
	p.Schedule.Enabled = enabled

	// Write back to YAML
	yamlBytes, err := yaml.Marshal(p)
	if err != nil {
		return fmt.Errorf("scheduler: marshal pipeline to YAML: %w", err)
	}

	if err := os.WriteFile(path, yamlBytes, 0o600); err != nil {
		return fmt.Errorf("scheduler: write pipeline file: %w", err)
	}
	// The creation mode does not apply to an existing path; force it (G2.5/G2.8).
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("scheduler: chmod pipeline file: %w", err)
	}

	log.Info().
		Str("pipeline", pipelineName).
		Bool("enabled", enabled).
		Msg("scheduler: schedule updated")

	return nil
}
