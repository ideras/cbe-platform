package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"exam-platform/internal/clock"
	"exam-platform/internal/config"
	"exam-platform/internal/httpapi"
	"exam-platform/internal/runner"
	"exam-platform/internal/service"
	"exam-platform/internal/storage"
	"exam-platform/internal/workspace"
)

func Run(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", cfg.Bind)
	if err != nil {
		return fmt.Errorf("listener preflight: %w", err)
	}
	defer listener.Close()
	if err := cfg.Prepare(); err != nil {
		return fmt.Errorf("configuration preflight: %w", err)
	}
	store, err := storage.Open(ctx, cfg.Database)
	if err != nil {
		return err
	}
	defer store.Close()
	if backup := store.UpgradeBackup(); backup != "" {
		logger.Info("database copied before it was upgraded; keep it until the new version has proven itself", "backup", backup)
	}
	app, err := newServices(ctx, cfg, store, logger)
	if err != nil {
		return err
	}
	defer app.images.Close()
	if err := app.reconcile(ctx, logger); err != nil {
		return err
	}
	logger.Info("server ready", "release", cfg.Version, "bind", listener.Addr().String(), "classes", app.classCount, "sqlite", app.sqlite)
	options := httpapi.Options{AdminToken: cfg.AdminToken, Exams: app.exams, Publisher: app.publisher, Classes: app.classes, Proctor: app.sessions, Screenshots: app.images, Rules: app.sessions, MaxJSONBytes: cfg.MaxJSONBytes, Version: cfg.Version}
	var work workspaces
	if cfg.RunnerSocket != "" {
		if work, err = app.openWorkspaces(ctx, cfg, store, logger, &options); err != nil {
			return err
		}
	}
	httpServer := &http.Server{
		Handler: httpapi.New(app.clock, app.sessions, logger, options), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second,
		MaxHeaderBytes: 16 << 10,
	}
	running := startWorkers(ctx, cfg, app, work, logger)
	defer running.stop()
	return serve(ctx, httpServer, listener, running, logger)
}

// services are the exam server's services over its store, with what the server says about them once it is ready.
type services struct {
	clock      clock.System
	classes    *service.Classes
	sessions   *service.Sessions
	publisher  *service.Publisher
	images     *service.Screenshots
	exams      *service.Exams
	classCount int
	sqlite     string
}

// newServices builds the services over store. The screenshot service is the last step that can fail, so when there is an
// error nothing is left for the caller to close.
func newServices(ctx context.Context, cfg config.Config, store *storage.Store, logger *slog.Logger) (*services, error) {
	app := &services{clock: clock.System{}}
	app.classes = service.NewClasses(store, app.clock)
	known, err := app.classes.List(ctx)
	if err != nil {
		return nil, err
	}
	if len(known.Classes) == 0 {
		logger.Warn("no classes yet: add a class with its roster from the proctor dashboard before importing an exam")
	}
	app.classCount = len(known.Classes)
	if app.sqlite, err = store.SQLiteVersion(ctx); err != nil {
		return nil, err
	}
	if app.sessions, err = service.NewSessionsWithLimits(store, app.clock, service.AnswerLimits{PerAnswerBytes: cfg.MaxAnswerBytes, TotalBytes: cfg.MaxAnswersBytes}); err != nil {
		return nil, err
	}
	app.publisher = service.NewPublisher(store, app.clock)
	if app.images, err = service.NewScreenshots(store, app.sessions, cfg.Screenshots); err != nil {
		return nil, err
	}
	app.exams = service.NewExams(store, app.clock, app.sessions).RemovingFilesWith(app.images)
	return app, nil
}

// reconcile brings the screenshot folder and then the sessions up to date with what happened while the server was stopped.
func (app *services) reconcile(ctx context.Context, logger *slog.Logger) error {
	imageReport, err := app.images.Reconcile(ctx)
	if err != nil {
		return fmt.Errorf("screenshot startup reconciliation: %w", err)
	}
	if imageReport.RemovedRows > 0 || imageReport.RemovedOrphans > 0 || imageReport.RemovedDeleted > 0 {
		logger.Warn("screenshot startup reconciliation removed unavailable/orphan images", "rows", imageReport.RemovedRows, "orphans", imageReport.RemovedOrphans, "deleted_exams", imageReport.RemovedDeleted)
	}
	if _, err := app.sessions.Reconcile(ctx); err != nil {
		return fmt.Errorf("startup reconciliation: %w", err)
	}
	return nil
}

// workspaces are the services of workspace exams. Without a runner, every one is nil.
type workspaces struct {
	manager *workspace.Manager
	grader  *workspace.Grader
	builder *workspace.ImageBuilder
}

// openWorkspaces builds the services of workspace exams over the runner and adds them to the routes in options. The
// grading runs and image builds a stop interrupted are marked failed, and an exam with its own image is published only once
// the image is built.
func (app *services) openWorkspaces(ctx context.Context, cfg config.Config, store *storage.Store, logger *slog.Logger, options *httpapi.Options) (workspaces, error) {
	secret, err := os.ReadFile(cfg.RunnerSecretFile)
	if err != nil {
		return workspaces{}, fmt.Errorf("the runner's secret: %w", err)
	}
	blobs, err := workspace.NewBlobs(cfg.WorkspaceDir)
	if err != nil {
		return workspaces{}, fmt.Errorf("the workspace folder: %w", err)
	}
	repo := store.Workspaces()
	runnerClient := runner.NewClient(cfg.RunnerSocket, strings.TrimSpace(string(secret)))
	var work workspaces
	work.manager = workspace.NewManager(workspace.Options{Repo: repo, Runner: runnerClient, Blobs: blobs, Logger: logger, Now: app.clock.Now,
		SnapshotEvery: cfg.WorkspaceSnapshotEvery, Retention: cfg.WorkspaceRetention, TranscriptDir: filepath.Join(cfg.WorkspaceDir, "transcripts")})
	work.grader = workspace.NewGrader(work.manager, workspace.GraderOptions{Parallel: cfg.WorkspaceGradeParallel, DefaultTimeout: cfg.WorkspaceGradeTimeout})
	work.builder = workspace.NewImageBuilder(work.manager)
	options.Workspace = &workspace.Service{Manager: work.manager, Repo: repo, Grader: work.grader, Images: work.builder, Importer: &workspace.Importer{Repo: repo, Runner: runnerClient, Blobs: blobs, Now: app.clock.Now,
		Max: workspace.Resources{CPU: cfg.WorkspaceMaxCPU, MemoryMB: cfg.WorkspaceMaxMemoryMB, DiskMB: cfg.WorkspaceMaxDiskMB}, DefaultGrace: app.sessions.DefaultGraceSeconds}}
	if err := runnerClient.Ping(ctx); err != nil {
		logger.Warn("workspace exams are enabled but the runner does not answer yet; containers are made when it does", "socket", cfg.RunnerSocket, "error", err)
	}
	// The grading runs and the image builds a stop interrupted are over: they are marked failed before any request can ask about them.
	work.grader.Recover(ctx)
	work.builder.Recover(ctx)
	// An exam with its own image is published only once the image is built (decision P7-11).
	app.publisher.Gate = func(ctx context.Context, examID string) error {
		err := work.builder.CheckPublishable(ctx, examID)
		var blocked *workspace.PublishBlocked
		if errors.As(err, &blocked) {
			return &service.PublishBlockedError{Reason: blocked.Reason}
		}
		return err
	}
	return work, nil
}

// workers are the server's work beside the requests. The sessions' lifecycle and the screenshots' cleanup say on errs when
// they stop, which they should not do before the server stops.
type workers struct {
	errs    chan error
	cancel  context.CancelFunc
	running sync.WaitGroup
	work    workspaces
}

// startWorkers starts the sessions' lifecycle, the screenshots' cleanup and, with a runner, the workspaces' supervision,
// the grading runs and the image builds.
func startWorkers(ctx context.Context, cfg config.Config, app *services, work workspaces, logger *slog.Logger) *workers {
	workerCtx, cancel := context.WithCancel(ctx)
	w := &workers{errs: make(chan error, 2), cancel: cancel, work: work}
	w.start(func() { w.errs <- app.sessions.RunWorker(workerCtx, cfg.WorkerInterval, lifecycleLog(logger)) })
	w.start(func() {
		w.errs <- app.images.RunWorker(workerCtx, time.Minute, func(report service.ScreenshotReconcileReport) {
			if report.RemovedRows > 0 || report.RemovedOrphans > 0 || report.RemovedDeleted > 0 {
				logger.Warn("screenshot reconciliation removed unavailable/orphan images", "rows", report.RemovedRows, "orphans", report.RemovedOrphans, "deleted_exams", report.RemovedDeleted)
			}
		}, func(err error) {
			logger.Error("screenshot cleanup incomplete; will retry, instructor action required", "error", err)
		})
	})
	if work.manager != nil {
		w.start(func() { work.manager.Supervise(workerCtx) })
		w.start(func() { work.grader.Run(workerCtx) })
		w.start(func() { work.builder.Run(workerCtx) })
	}
	return w
}

func (w *workers) start(run func()) {
	w.running.Add(1)
	go func() {
		defer w.running.Done()
		run()
	}()
}

// stop stops every worker, waits for them and then closes the workspaces.
func (w *workers) stop() {
	w.cancel()
	w.running.Wait()
	if w.work.manager != nil {
		w.work.manager.Close()
	}
}

// lifecycleLog logs what a pass of the sessions' lifecycle changed.
func lifecycleLog(logger *slog.Logger) func(service.ReconcileReport) {
	return func(report service.ReconcileReport) {
		if report.GraceTransitions > 0 {
			logger.Info("sessions entered grace", "count", report.GraceTransitions)
		}
		if report.Finalizations > 0 {
			logger.Info("expired sessions finalized", "count", report.Finalizations)
		}
		if report.NetworkGaps > 0 {
			logger.Info("session heartbeat gaps detected", "count", report.NetworkGaps)
		}
		if report.Locks > 0 {
			logger.Info("sessions locked", "count", report.Locks)
		}
	}
}

// serve serves HTTP on listener until ctx ends, serving fails or a worker stops. Then it stops the workers and shuts the
// server down, giving the requests in progress 10 seconds to finish.
func serve(ctx context.Context, httpServer *http.Server, listener net.Listener, running *workers, logger *slog.Logger) error {
	stopped := make(chan error, 1)
	go func() { stopped <- httpServer.Serve(listener) }()
	var runErr error
	serveStopped := false
	select {
	case err := <-stopped:
		serveStopped = true
		if !errors.Is(err, http.ErrServerClosed) {
			runErr = fmt.Errorf("serve HTTP: %w", err)
		}
	case err := <-running.errs:
		if err != nil {
			runErr = fmt.Errorf("lifecycle worker: %w", err)
		}
		if err == nil && ctx.Err() == nil {
			runErr = fmt.Errorf("lifecycle worker stopped unexpectedly")
		}
	case <-ctx.Done():
	}
	running.cancel()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		httpServer.Close()
		runErr = errors.Join(runErr, fmt.Errorf("shutdown HTTP: %w", err))
	}
	if !serveStopped {
		if err := <-stopped; !errors.Is(err, http.ErrServerClosed) {
			runErr = errors.Join(runErr, err)
		}
	}
	logger.Info("server stopped")
	return runErr
}
