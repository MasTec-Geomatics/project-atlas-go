package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/database"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/monitor"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/pipeline"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/telemetry"
	"github.com/jackc/pgx/v5/pgxpool"
)

var version = "0.1.0"

func main() {
	if err := run(); err != nil {
		slog.Error("worker_stopped", "error", err)
		os.Exit(1)
	}
}

func run() (result error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger, shutdownTelemetry, err := telemetry.Setup(ctx, "atlas-worker", os.Getenv("APP_ENV"), version)
	if err != nil {
		return err
	}
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		result = errors.Join(result, shutdownTelemetry(shutdown))
	}()

	pool, err := openReference(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()
	artifactLimit, err := positiveEnv("ATLAS_MAX_ARTIFACT_BYTES", 16<<30)
	if err != nil {
		return err
	}
	retention, err := positiveEnv("ATLAS_ARTIFACT_RETENTION_SECONDS", 604800)
	if err != nil || retention > int64((1<<63-1)/time.Second) {
		return errors.New("invalid artifact retention period")
	}
	cacheBytes, err := positiveEnv("ATLAS_ARTIFACT_CACHE_BYTES", 64<<30)
	if err != nil {
		return err
	}
	extractLimit, err := positiveEnv("ATLAS_MAX_EXTRACT_BYTES", 32<<30)
	if err != nil {
		return err
	}
	featureLimit, err := positiveEnv("ATLAS_MAX_TRANSFORM_BYTES", 16<<30)
	if err != nil {
		return err
	}
	limits, err := loadLimits()
	if err != nil {
		return err
	}
	seconds, err := positiveEnv("ATLAS_LOAD_TIMEOUT_SECONDS", 21600)
	if err != nil || seconds > 86400 {
		return errors.New("ATLAS_LOAD_TIMEOUT_SECONDS must be between 1 and 86400")
	}
	files, err := artifact.New(getenv("ATLAS_ARTIFACT_DIR", "/var/lib/atlas-artifacts"), artifactLimit)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, files.Close()) }()
	processor, err := pipeline.New(ctx, pool, files, logger, pipeline.Limits{
		ArtifactRetention: time.Duration(retention) * time.Second, ArtifactCacheBytes: cacheBytes,
		WorkDir: getenv("ATLAS_WORK_DIR", "/tmp/atlas-work"), OGRBinary: getenv("ATLAS_OGR_BINARY", "/usr/bin/ogr2ogr"),
		ExtractBytes: extractLimit, FeatureBytes: featureLimit, ArchiveFiles: 10000,
		ArcGIS: acquisition.ArcGISPolicy{PageSize: 100, MaxFeatures: 1_000_000, MaxPageBytes: 64 << 20},
		HTTP: acquisition.Policy{
			Attempts: 4, RequestTimeout: 2 * time.Hour, InitialBackoff: time.Second,
			MaxBackoff: 30 * time.Second, MaxRetryAfter: 2 * time.Minute,
		},
	})
	if err != nil {
		return err
	}
	defer processor.Close()
	checks, err := monitor.New(pool)
	if err != nil {
		return errors.New("initialize source monitoring")
	}
	registerChecks := checks.Register(acquisition.Policy{
		Attempts: 3, RequestTimeout: 30 * time.Second, InitialBackoff: time.Second,
		MaxBackoff: 20 * time.Second, MaxRetryAfter: 30 * time.Second,
	}, processor.ProviderPermit, logger)
	checkInterval := time.Duration(0)
	if os.Getenv("ATLAS_SOURCE_CHECK_INTERVAL_SECONDS") != "" {
		n, err := positiveEnv("ATLAS_SOURCE_CHECK_INTERVAL_SECONDS", 0)
		if err != nil || n < 60 || n > 365*86400 {
			return errors.New("ATLAS_SOURCE_CHECK_INTERVAL_SECONDS must be between 60 and 31536000")
		}
		checkInterval = time.Duration(n) * time.Second
	}
	worker, err := execution.NewWorker(pool, logger, time.Duration(seconds)*time.Second, limits, processor.Prepare, registerChecks, checks.RegisterInspection(processor.Inspect))
	if err != nil {
		return err
	}
	store, err := execution.New(pool)
	if err != nil {
		return errors.New("initialize reference reconciler")
	}
	registration, err := store.ObserveLoads()
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, registration.Unregister()) }()
	if err := worker.Start(context.Background()); err != nil {
		return errors.New("start reference queue")
	}
	logger.Info("worker_started")

	done := make(chan struct{})
	go func() {
		defer close(done)
		reconcile(ctx, store, processor, checks, checkInterval, logger)
	}()
	<-ctx.Done()
	<-done
	stop()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	err = worker.Stop(shutdown)
	cancel()
	if err == nil {
		return nil
	}
	force, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := worker.StopAndCancel(force); err != nil {
		return errors.New("worker shutdown timed out")
	}
	return nil
}

func loadLimits() (execution.LoadLimits, error) {
	var limits execution.LoadLimits
	total, err := positiveEnv("ATLAS_WORKER_CONCURRENCY", 4)
	if err != nil || total > 16 {
		return limits, errors.New("ATLAS_WORKER_CONCURRENCY must be between 1 and 16")
	}
	heavy, err := positiveEnv("ATLAS_MAX_HEAVY_LOADS", 1)
	if err != nil {
		return limits, err
	}
	perHost, err := positiveEnv("ATLAS_LOADS_PER_HOST", 3)
	if err != nil {
		return limits, err
	}
	overrides := getenv("ATLAS_HOST_LOAD_LIMITS", `{}`)
	if err := json.Unmarshal([]byte(overrides), &limits.HostLimits); err != nil || limits.HostLimits == nil {
		return limits, errors.New("ATLAS_HOST_LOAD_LIMITS must be a JSON object of hostnames and limits")
	}
	limits.Total, limits.Heavy, limits.PerHost = int(total), int(heavy), int(perHost)
	return limits, limits.Validate()
}

func openReference(ctx context.Context) (*pgxpool.Pool, error) {
	dsn := os.Getenv("REFERENCE_DATABASE_URL")
	if dsn == "" {
		return nil, errors.New("REFERENCE_DATABASE_URL is required")
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, errors.New("invalid reference database configuration")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var database string
	if err := pool.QueryRow(ctx, "SELECT current_database()").Scan(&database); err != nil || database != migrations.Reference {
		pool.Close()
		return nil, errors.New("worker requires the reference database")
	}
	return pool, nil
}

func getenv(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func positiveEnv(name string, fallback int64) (int64, error) {
	n, err := strconv.ParseInt(getenv(name, strconv.FormatInt(fallback, 10)), 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return n, nil
}

func reconcile(ctx context.Context, store *execution.Store, processor *pipeline.Pipeline, checks *monitor.Checks, checkInterval time.Duration, logger *slog.Logger) {
	interval := time.NewTicker(30 * time.Second)
	defer interval.Stop()
	for {
		check, cancel := context.WithTimeout(ctx, 20*time.Second)
		if err := store.Reconcile(check); err != nil && ctx.Err() == nil {
			logger.WarnContext(ctx, "reference_reconciliation_failed", "cause", database.FailureKind(err))
		}
		cancel()
		schedule, stop := context.WithTimeout(ctx, 20*time.Second)
		if err := checks.Schedule(schedule, checkInterval); err != nil && ctx.Err() == nil {
			logger.WarnContext(ctx, "schedule_source_checks_failed", "cause", database.FailureKind(err))
		}
		stop()
		processor.Prune(ctx)
		select {
		case <-ctx.Done():
			return
		case <-interval.C:
		}
	}
}
