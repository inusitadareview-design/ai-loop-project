// Package main is the entry point of the AI Loop Project CLI.
// It loads the settings file, initializes the structured logger, and
// dispatches execution to the appropriate subcommand. Subcommands that
// are not yet implemented print a placeholder and exit successfully,
// preserving the binary's contract while the corresponding features
// are built in later sprints (see .ai/STATUS_AND_PROCESS.md).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"

	"github.com/SEU_USUARIO/ai-loop-project/internal/api"
	"github.com/SEU_USUARIO/ai-loop-project/internal/engine"
	"github.com/SEU_USUARIO/ai-loop-project/internal/memory"
	"github.com/SEU_USUARIO/ai-loop-project/internal/observability"
	"github.com/SEU_USUARIO/ai-loop-project/internal/router"
	"github.com/SEU_USUARIO/ai-loop-project/internal/scheduler"
	"github.com/SEU_USUARIO/ai-loop-project/pkg/config"
)

// Version is the application version. It defaults to "dev" and is
// overridden at build time via ldflags (see Makefile build target).
var Version = "dev"

// App bundles the runtime dependencies (config + logger) shared by
// every subcommand. Subcommands receive *App via closure, keeping the
// cobra.Command tree pure and testable without a real filesystem.
type App struct {
	Config *config.Config
	Logger *observability.Logger
}

// run is the real entry point. It returns an error instead of calling
// os.Exit so tests can assert on failures without forking the process.
func run() error {
	ctx := context.Background()

	settingsPath := config.ResolveSettingsPath(os.Getenv("AILOOP_SETTINGS"),
		config.DataSettingsPath, config.DefaultSettingsPath)

	cfg, err := config.Load(ctx, settingsPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	logger, err := observability.New(cfg)
	if err != nil {
		return fmt.Errorf("init logger: %w", err)
	}
	defer func() {
		if err := logger.Close(); err != nil {
			// Last-resort stderr write — logger is already closed/broken.
			fmt.Fprintf(os.Stderr, "ailoop: close logger: %v\n", err)
		}
	}()

	app := &App{Config: cfg, Logger: logger}
	// v1.137.1: an override is never silent (G5.1). The logger only exists after
	// config.Load, so the warnings are collected there and emitted here.
	for _, w := range cfg.LimitWarnings() {
		log.Warn().Str("detail", w).Msg("limits_override accepted a value outside the recommended bound")
	}
	// v1.137.3: an override with no effect is information, not an exception.
	for _, n := range cfg.LimitNotices() {
		log.Info().Str("detail", n).Msg("limits_override has no effect")
	}
	log.Info().
		Str("version", Version).
		Str("environment", cfg.App.Environment).
		Msg("ailoop starting")

	root := app.newRootCmd()
	return root.ExecuteContext(ctx)
}

// newRootCmd builds the cobra command tree. Every subcommand is
// registered here; unimplemented ones use the stub helper.
func (a *App) newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "ailoop",
		Short: "AI Loop Project — autonomous AI pipeline orchestrator",
		Long: `AI Loop Project executes autonomous work loops
(plan → execute → review → publish) routing AI calls via OmniRoute,
with token optimization in Rust and orchestration in Go.

Use "ailoop [command] --help" for more information about a command.`,
		Version:       Version,
		SilenceUsage:  true,
		SilenceErrors: true, // we print errors ourselves with structured logger
	}

	root.AddCommand(
		a.newRunCmd(),
		a.newDiscoverCmd(),
		a.newModelsCmd(),
		a.newComboCmd(),
		a.newPipelinesCmd(),
		a.newMemoryCmd(),
		a.newScheduleCmd(),
		a.newBudgetCmd(),
		a.newDashboardCmd(),
		a.newStatusCmd(),
	)

	return root
}

// stub returns a *cobra.Command that prints a "not implemented"
// placeholder and exits cleanly. Used for subcommands whose real
// implementation belongs to a future sprint (R1 — one change at a time).
func stub(use, short string) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			log.Info().Str("command", use).Msg("not implemented yet")
			fmt.Fprintf(cmd.OutOrStdout(), "ailoop %s: not implemented yet (see .ai/STATUS_AND_PROCESS.md)\n", use)
			return nil
		},
	}
}

// --- Subcommand stubs (real implementations in later sprints) ---

// cliPipelineNameRegex gates the name BEFORE it is joined into a path (G2.2).
// Same pattern as internal/api/pipelines.go:35, which is unexported and cannot
// be imported; the duplication is registered in STATUS §4 for unification.
var cliPipelineNameRegex = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func (a *App) newRunCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "run <pipeline>",
		Short: "Execute a named pipeline once",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if !cliPipelineNameRegex.MatchString(name) {
				return fmt.Errorf("run: invalid pipeline name %q", name)
			}
			ctx := cmd.Context()
			path := filepath.Join(a.Config.Paths.PipelinesDir, name+".yaml")
			p, err := engine.LoadPipeline(ctx, path)
			if err != nil {
				return fmt.Errorf("run %s: %w", name, err)
			}
			_, _, sched, err := a.buildRuntime()
			if err != nil {
				return err
			}
			// The scheduler owns the per-pipeline lock (G4.3) and the
			// failure counter (G4.1); calling eng.Run directly would
			// bypass both and race a dashboard-triggered run.
			result, err := sched.RunNow(ctx, p)
			if err != nil {
				return fmt.Errorf("run %s: %w", name, err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "pipeline %s: %v\n", result.PipelineName, result.Status)
			if result.Error != nil {
				return fmt.Errorf("run %s: %w", name, result.Error)
			}
			for _, k := range sortedKeys(result.Outputs) {
				fmt.Fprintf(cmd.OutOrStdout(), "  %s: %d bytes\n", k, len(result.Outputs[k]))
			}
			return nil
		},
	}
}

// sortedKeys keeps the CLI output deterministic: Go map iteration is random
// and a consumer must not infer stage order from it (RULES -> Serialization).
func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func (a *App) newDiscoverCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "discover",
		Short: "Resolve the OmniRoute endpoint via the I4 discovery chain",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// ENV_OVERRIDE is READ, never inferred from the URL shape: resolveOnce
			// returns the env value first, so a set var means the env branch won.
			// When it is unset the endpoint came from DNS or the default and this
			// command does not guess which - re-probing DNS here would duplicate I4
			// and could disagree with the Resolver's own probe.
			override := "unset"
			if strings.TrimSpace(os.Getenv("OMNI_ROUTE_URL")) != "" {
				override = "set"
			}
			endpoint, err := router.NewResolver(a.Config, a.Logger).Resolve(cmd.Context())
			if err != nil {
				return fmt.Errorf("discover: resolve endpoint: %w", err)
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
			fmt.Fprintln(w, "FIELD\tVALUE")
			fmt.Fprintf(w, "ENDPOINT\t%s\n", endpoint)
			fmt.Fprintf(w, "ENV_OVERRIDE\t%s\n", override)
			return w.Flush()
		},
	}
}

func (a *App) newModelsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "models",
		Short: "List configured providers and their resolved endpoints",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			resolver := router.NewResolver(a.Config, a.Logger)
			chain := a.Config.Routing.FallbackChain()
			inChain := make(map[string]bool, len(chain))
			names := make(map[string]bool, len(chain))
			for _, n := range chain {
				inChain[n] = true
				names[n] = true
			}
			// The row set is the UNION of the fallback chain and providers.list.
			// A chain member need not appear in providers.list, and iterating only
			// the list hid the provider the router actually uses: measured with the
			// package fixture, providers.list was EMPTY while chain was [omniroute],
			// so the report printed a header and no rows (G5.1).
			for _, p := range a.Config.Providers.List() {
				names[p.Name] = true
			}
			var sorted []string
			for n := range names {
				sorted = append(sorted, n)
			}
			sort.Strings(sorted)
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
			fmt.Fprintln(w, "PROVIDER\tURL\tIN_CHAIN\tRESOLVED")
			for _, n := range sorted {
				url, err := resolver.ResolveProvider(ctx, n)
				mark, state := "no", "ok"
				if inChain[n] {
					mark = "yes"
				}
				if err != nil {
					// Never silent: the cause is shown instead of a fabricated URL.
					state, url = "error", err.Error()
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", n, url, mark, state)
			}
			return w.Flush()
		},
	}
}

func (a *App) newComboCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "combo",
		Short: "Show the model alias and fallbacks each pipeline declares (cannot tell a combo from a plain model; only OmniRoute knows)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			dir := a.Config.Paths.PipelinesDir
			entries, err := os.ReadDir(dir)
			if err != nil {
				if os.IsNotExist(err) {
					fmt.Fprintln(cmd.OutOrStdout(), "No pipelines found.")
					return nil
				}
				return fmt.Errorf("combo: read dir %q: %w", dir, err)
			}
			type row struct{ name, preferred, fallbacks string }
			var rows []row
			for _, entry := range entries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
					continue
				}
				name := strings.TrimSuffix(entry.Name(), ".yaml")
				// Defense in depth: ReadDir yields basenames, never a caller path.
				if !cliPipelineNameRegex.MatchString(name) {
					fmt.Fprintf(cmd.ErrOrStderr(), "combo: skipping %q: invalid pipeline name\n", entry.Name())
					continue
				}
				p, err := engine.LoadPipeline(ctx, filepath.Join(dir, name+".yaml"))
				if err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "combo: skipping %q: %v\n", entry.Name(), err)
					continue
				}
				preferred, fallbacks := p.Model.Preferred, strings.Join(p.Model.Fallbacks, ", ")
				if preferred == "" {
					preferred = "-"
				}
				if fallbacks == "" {
					fallbacks = "-"
				}
				rows = append(rows, row{name: p.Name, preferred: preferred, fallbacks: fallbacks})
			}
			if len(rows) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No pipelines found.")
				return nil
			}
			sort.Slice(rows, func(i, j int) bool { return rows[i].name < rows[j].name })
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
			fmt.Fprintln(w, "PIPELINE\tPREFERRED\tFALLBACKS")
			for _, r := range rows {
				fmt.Fprintf(w, "%s\t%s\t%s\n", r.name, r.preferred, r.fallbacks)
			}
			return w.Flush()
		},
	}
}

func (a *App) newPipelinesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "pipelines",
		Short: "List the pipeline definitions in the pipelines directory",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			dir := a.Config.Paths.PipelinesDir
			entries, err := os.ReadDir(dir)
			if err != nil {
				if os.IsNotExist(err) {
					fmt.Fprintln(cmd.OutOrStdout(), "No pipelines found.")
					return nil
				}
				return fmt.Errorf("pipelines: read dir %q: %w", dir, err)
			}
			type row struct {
				name, description, schedule string
				stages                      int
			}
			var rows []row
			for _, entry := range entries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
					continue
				}
				name := strings.TrimSuffix(entry.Name(), ".yaml")
				// Defense in depth: ReadDir yields basenames, never a caller path.
				if !cliPipelineNameRegex.MatchString(name) {
					fmt.Fprintf(cmd.ErrOrStderr(), "pipelines: skipping %q: invalid pipeline name\n", entry.Name())
					continue
				}
				p, err := engine.LoadPipeline(ctx, filepath.Join(dir, name+".yaml"))
				if err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "pipelines: skipping %q: %v\n", entry.Name(), err)
					continue
				}
				schedule := "off"
				if p.Schedule.Enabled {
					schedule = p.Schedule.Cron
				}
				rows = append(rows, row{name: p.Name, description: p.Description, stages: len(p.Stages), schedule: schedule})
			}
			if len(rows) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No pipelines found.")
				return nil
			}
			sort.Slice(rows, func(i, j int) bool { return rows[i].name < rows[j].name })
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tDESCRIPTION\tSTAGES\tSCHEDULE")
			for _, r := range rows {
				fmt.Fprintf(w, "%s\t%s\t%d\t%s\n", r.name, r.description, r.stages, r.schedule)
			}
			return w.Flush()
		},
	}
}

func (a *App) newMemoryCmd() *cobra.Command {
	var limit int
	c := &cobra.Command{
		Use:   "memory [pipeline]",
		Short: "Inspect persistent memory: list pipelines or show events",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := a.Config.Paths.MemoryDir
			if len(args) == 0 {
				return a.memoryListPipelines(cmd, dir)
			}
			return a.memoryShowEvents(cmd, dir, args[0], limit)
		},
	}
	c.Flags().IntVar(&limit, "limit", 50, "max events to show (max 500)")
	return c
}

// memoryListPipelines derives the ids from the *.events.jsonl files, the same
// way GetSpentToday does (store.go:672-683); the Store exposes no ListPipelines.
func (a *App) memoryListPipelines(cmd *cobra.Command, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintln(cmd.OutOrStdout(), "No pipelines with memory.")
			return nil
		}
		return fmt.Errorf("memory: read dir %q: %w", dir, err)
	}
	type row struct {
		name   string
		events int
	}
	var rows []row
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".events.jsonl") {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ".events.jsonl")
		// #nosec G304 -- dir is cfg.Paths.MemoryDir at the only call site (newMemoryCmd RunE);
		// e.Name() is an os.ReadDir basename, never request-supplied. No traversal source.
		data, rerr := os.ReadFile(filepath.Join(dir, e.Name()))
		if rerr != nil {
			fmt.Fprintf(cmd.ErrOrStderr(), "memory: skipping %q: %v\n", e.Name(), rerr)
			continue
		}
		rows = append(rows, row{name: name, events: strings.Count(string(data), "\n")})
	}
	if len(rows) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "No pipelines with memory.")
		return nil
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].name < rows[j].name })
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
	fmt.Fprintln(w, "PIPELINE\tEVENTS")
	for _, r := range rows {
		fmt.Fprintf(w, "%s\t%d\n", r.name, r.events)
	}
	return w.Flush()
}

func (a *App) memoryShowEvents(cmd *cobra.Command, dir, name string, limit int) error {
	// Defense in depth, mirroring run: the store sanitizes with filepath.Base,
	// but an invalid name must be refused at the boundary, not silently rewritten.
	if !cliPipelineNameRegex.MatchString(name) {
		return fmt.Errorf("memory: invalid pipeline name %q", name)
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	mem, err := memory.NewStore(dir)
	if err != nil {
		return fmt.Errorf("memory: open store: %w", err)
	}
	evs, err := mem.LastN(cmd.Context(), name, limit)
	if err != nil {
		return fmt.Errorf("memory: read events for %q: %w", name, err)
	}
	if len(evs) == 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "No events for pipeline %q.\n", name)
		return nil
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
	fmt.Fprintln(w, "TIMESTAMP\tTYPE\tSTAGE\tDATA_SUMMARY")
	for _, ev := range evs {
		stage := ev.StageID
		if stage == "" {
			stage = "-"
		}
		summary := ""
		if len(ev.Data) > 0 {
			keys := make([]string, 0, len(ev.Data))
			for k := range ev.Data {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			parts := make([]string, 0, len(keys))
			for _, k := range keys {
				parts = append(parts, fmt.Sprintf("%s=%v", k, ev.Data[k]))
			}
			summary = strings.Join(parts, ", ")
			if len(summary) > 80 {
				summary = summary[:77] + "..."
			}
		}
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\n", ev.Timestamp, ev.Type, stage, summary)
	}
	return w.Flush()
}

func (a *App) newScheduleCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "schedule",
		Short: "Show scheduler state and scheduled pipelines",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			globalOn := a.Config.Scheduler.Enabled
			state := "off"
			if globalOn {
				state = "on"
			}
			// P5: the GLOBAL state is printed BEFORE any per-pipeline cron, so a
			// cron can never be read as a promise while the scheduler is off.
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
			fmt.Fprintln(w, "FIELD\tVALUE")
			fmt.Fprintf(w, "SCHEDULER\t%s\n", state)
			fmt.Fprintf(w, "TIMEZONE\t%s\n", a.Config.Scheduler.Timezone)
			if err := w.Flush(); err != nil {
				return fmt.Errorf("schedule: write state: %w", err)
			}
			// ReadDir + LoadPipeline, the pipelines pattern (v1.145.0). ListScheduled
			// is a *Scheduler method and building one dereferences a.Logger, which a
			// read-only report must not require. The filter mirrors scheduler.go:622.
			entries, err := os.ReadDir(a.Config.Paths.PipelinesDir)
			if err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("schedule: read pipelines dir: %w", err)
			}
			type row struct{ name, cron, state string }
			var rows []row
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
					continue
				}
				p, lerr := engine.LoadPipeline(ctx, filepath.Join(a.Config.Paths.PipelinesDir, e.Name()))
				if lerr != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "schedule: skipping %q: %v\n", e.Name(), lerr)
					continue
				}
				if !p.Schedule.Enabled || p.Schedule.Cron == "" {
					continue
				}
				st := "blocked"
				if globalOn {
					st = "scheduled"
				}
				rows = append(rows, row{name: p.Name, cron: p.Schedule.Cron, state: st})
			}
			if len(rows) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No scheduled pipelines.")
				return nil
			}
			sort.Slice(rows, func(i, j int) bool { return rows[i].name < rows[j].name })
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
			fmt.Fprintln(tw, "PIPELINE\tCRON\tSTATE")
			for _, r := range rows {
				fmt.Fprintf(tw, "%s\t%s\t%s\n", r.name, r.cron, r.state)
			}
			return tw.Flush()
		},
	}
}

func (a *App) newBudgetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "budget",
		Short: "Show daily budget state: limit, spent and remaining",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			// Only the memory store is needed. buildRuntime() would pull in the
			// router, engine and scheduler (and a.Logger) for a read-only report.
			mem, err := memory.NewStore(a.Config.Paths.MemoryDir)
			if err != nil {
				return fmt.Errorf("budget: open memory store: %w", err)
			}
			spent, err := mem.GetSpentToday(ctx)
			if err != nil {
				return fmt.Errorf("budget: read spent: %w", err)
			}
			limit := a.Config.Budget.DailyLimitUSD
			remaining := limit - spent
			if remaining < 0 {
				remaining = 0
			}
			pct := "n/a"
			if limit > 0 {
				pct = fmt.Sprintf("%.1f%%", spent/limit*100)
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
			fmt.Fprintln(w, "FIELD\tVALUE")
			fmt.Fprintf(w, "DAILY_LIMIT\t$%.4f\n", limit)
			fmt.Fprintf(w, "SPENT\t$%.4f\n", spent)
			fmt.Fprintf(w, "REMAINING\t$%.4f\n", remaining)
			fmt.Fprintf(w, "PERCENTAGE\t%s\n", pct)
			return w.Flush()
		},
	}
}

func (a *App) newDashboardCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "dashboard",
		Short: "Start the HTTP server for the web dashboard",
		Long: `Starts the HTTP server that serves the React dashboard
and exposes the REST API at /api/v1/*. The server binds to the
host/port configured in settings.yaml (default 127.0.0.1:8080).

Press Ctrl+C to stop gracefully.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runDashboard(cmd.Context())
		},
	}
}

// runDashboard wires up the engine, scheduler, memory, and API server
// and blocks until ctx is canceled.
// buildRuntime assembles the engine, memory store and scheduler shared by the
// dashboard and the CLI subcommands (P1: no duplicated wiring). It does NOT
// start the scheduler and does NOT build the API server: sched.SetHub must
// still run AFTER api.NewServer in runDashboard.
func (a *App) buildRuntime() (*engine.Engine, *memory.Store, *scheduler.Scheduler, error) {
	// Build tracer for X-Ray observability (I2).
	tracer := observability.NewTracer(a.Logger)

	// Build router client with tracer for HTTP call logging.
	routerClient := router.NewClient(tracer)
	// routing.max_requests_retries reaches the 429 loop here, once at boot.
	// Config is immutable at runtime; 0/absent keeps the built-in default (G6.1).
	routerClient.SetRateLimitRetries(a.Config.Routing.MaxRequestsRetries)

	// Build resolver for provider discovery.
	resolver := router.NewResolver(a.Config, a.Logger)

	// Build engine with real dependencies (not stub mode).
	eng := engine.NewEngineWithDeps(routerClient, resolver)
	eng.SetConfig(a.Config)

	// Resolve outputs directory to absolute path so drafts are always
	// saved in the project's data/outputs/ regardless of cwd.
	outputsDir := a.Config.Paths.OutputsDir
	if outputsDir == "" {
		outputsDir = "data/outputs"
	}
	absOutputsDir, err := filepath.Abs(outputsDir)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("resolve outputs dir: %w", err)
	}
	eng.SetOutputsDir(absOutputsDir)

	// Build memory store.
	mem, err := memory.NewStore(a.Config.Paths.MemoryDir)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("init memory store: %w", err)
	}

	// Wire engine to memory store for event persistence (I5, G4.2).
	eng.SetStore(mem)

	// Build scheduler.
	sched, err := scheduler.New(eng, a.Config, a.Logger)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("init scheduler: %w", err)
	}

	return eng, mem, sched, nil
}

func (a *App) runDashboard(ctx context.Context) error {
	eng, mem, sched, err := a.buildRuntime()
	if err != nil {
		return err
	}

	// Build API server.
	srv, err := api.NewServer(a.Config, a.Logger, sched, mem, eng, Version)
	if err != nil {
		return fmt.Errorf("init api server: %w", err)
	}

	// Connect scheduler to WebSocket hub for real-time events
	sched.SetHub(srv.Hub())

	// Start scheduler in background.
	schedCtx, schedCancel := context.WithCancel(ctx)
	defer schedCancel()
	go func() { _ = sched.Start(schedCtx) }()

	// Listen for SIGTERM/SIGINT.
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	log.Info().
		Str("host", a.Config.Server.Host).
		Int("port", a.Config.Server.Port).
		Msg("dashboard: starting HTTP server")

	return srv.ListenAndServe(ctx)
}

func (a *App) newStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show version, scheduler state and resolved paths of this installation",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// The GLOBAL scheduler state, not a per-pipeline cron: a schedule
			// that never fires must not read as active (P5, G5.1).
			scheduler := "off"
			if a.Config.Scheduler.Enabled {
				scheduler = "on"
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
			fmt.Fprintln(w, "FIELD\tVALUE")
			fmt.Fprintf(w, "VERSION\t%s\n", Version)
			fmt.Fprintf(w, "ENVIRONMENT\t%s\n", a.Config.App.Environment)
			fmt.Fprintf(w, "SCHEDULER\t%s\n", scheduler)
			fmt.Fprintf(w, "PIPELINES_DIR\t%s\n", a.Config.Paths.PipelinesDir)
			fmt.Fprintf(w, "MEMORY_DIR\t%s\n", a.Config.Paths.MemoryDir)
			fmt.Fprintf(w, "OUTPUTS_DIR\t%s\n", a.Config.Paths.OutputsDir)
			return w.Flush()
		},
	}
}

// main is a thin wrapper around run. It exists solely to translate the
// returned error into an exit code — business logic lives in run() so
// that tests can exercise it without spawning a subprocess.
func main() {
	if err := run(); err != nil {
		// At this point the logger may already be closed by the defer
		// inside run(), so fall back to stderr for the final message.
		if !errors.Is(err, context.Canceled) {
			fmt.Fprintf(os.Stderr, "ailoop: %v\n", err)
		}
		os.Exit(1)
	}
}
