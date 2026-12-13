package pipeline

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/pipeline/pipelinedb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/spatial"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
)

type Limits struct {
	WorkDir      string
	OGRBinary    string
	ExtractBytes int64
	FeatureBytes int64
	ArchiveFiles int
	ArcGIS       acquisition.ArcGISPolicy
	HTTP         acquisition.Policy
}

type Pipeline struct {
	pool     *pgxpool.Pool
	store    *artifact.Store
	logger   *slog.Logger
	limits   Limits
	stages   metric.Int64Counter
	duration metric.Float64Histogram
}

func New(pool *pgxpool.Pool, store *artifact.Store, logger *slog.Logger, limits Limits) (*Pipeline, error) {
	if !filepath.IsAbs(limits.WorkDir) || !filepath.IsAbs(limits.OGRBinary) ||
		limits.ExtractBytes <= 0 || limits.FeatureBytes <= 0 || limits.ArchiveFiles <= 0 {
		return nil, errors.New("invalid pipeline limits")
	}
	if err := os.MkdirAll(limits.WorkDir, 0o700); err != nil {
		return nil, err
	}
	meter := otel.Meter("atlas/pipeline")
	count, err := meter.Int64Counter("atlas.pipeline.stages")
	if err != nil {
		return nil, err
	}
	duration, err := meter.Float64Histogram("atlas.pipeline.stage.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	return &Pipeline{pool: pool, store: store, logger: logger, limits: limits, stages: count, duration: duration}, nil
}

type source struct {
	revision   int64
	id         int64
	provider   int64
	ordinal    int32
	part       string
	config     registry.Config
	hosts      []string
	minSpacing time.Duration
}

type metadata map[string]any

func (p *Pipeline) Prepare(ctx context.Context, run execution.Run) (execution.Publish, error) {
	q := pipelinedb.New(p.pool)
	if err := q.FailInterruptedStages(ctx, pipelinedb.FailInterruptedStagesParams{
		ExecutionID: run.ID, Attempt: run.Attempt,
	}); err != nil {
		return nil, err
	}
	planned, err := stage(ctx, p, q, run, source{}, "plan", func(ctx context.Context) ([]source, metadata, error) {
		sources, err := p.plan(ctx, run)
		return sources, metadata{"sources": len(sources)}, err
	})
	if err != nil {
		return nil, err
	}
	for _, item := range planned {
		if err := p.prepareSource(ctx, run, item); err != nil {
			return nil, err
		}
	}
	return func(ctx context.Context, tx pgx.Tx) error {
		q := pipelinedb.New(tx)
		_, err := stage(ctx, p, q, run, source{}, "publish", func(ctx context.Context) (struct{}, metadata, error) {
			return struct{}{}, nil, spatial.PublishState(ctx, tx, run.ID, run.Attempt)
		})
		return err
	}, nil
}

func (p *Pipeline) plan(ctx context.Context, run execution.Run) ([]source, error) {
	var snapshot struct {
		Sources []execution.RevisionSnapshot `json:"sources"`
	}
	if err := json.Unmarshal(run.Configuration, &snapshot); err != nil || len(snapshot.Sources) == 0 {
		return nil, errors.New("invalid run configuration")
	}
	result := make([]source, 0, len(snapshot.Sources))
	for _, revision := range snapshot.Sources {
		var config registry.Config
		if err := json.Unmarshal(revision.Configuration, &config); err != nil {
			return nil, errors.New("invalid source configuration")
		}
		if config.Adapter != registry.DirectHTTP && config.Adapter != registry.ArcGIS && config.Adapter != registry.GoAnywhere {
			return nil, errors.New("source adapter is not enabled for worker processing")
		}
		parts := []string{""}
		if config.Adapter == registry.GoAnywhere && strings.Contains(config.ArchiveMember+config.Layer+config.Endpoint, "{county}") {
			var err error
			parts, err = p.counties(ctx, run.State)
			if err != nil {
				return nil, err
			}
		}
		var policy struct {
			AllowedHosts     []string `json:"allowed_hosts"`
			MinSpacingMillis int64    `json:"minimum_spacing_millis"`
		}
		if err := json.Unmarshal(revision.RequestPolicy, &policy); err != nil || len(policy.AllowedHosts) == 0 || policy.MinSpacingMillis < 0 || policy.MinSpacingMillis > 60000 {
			return nil, errors.New("invalid source provider policy")
		}
		for _, part := range parts {
			resolved, err := config.Resolve(run.State, part)
			if err != nil {
				return nil, err
			}
			result = append(result, source{
				revision: revision.RevisionID, id: revision.SourceID, provider: revision.ProviderID,
				ordinal: int32(len(result) + 1), config: resolved, hosts: policy.AllowedHosts, part: part,
				minSpacing: time.Duration(max(policy.MinSpacingMillis, 1000)) * time.Millisecond,
			})
		}
	}
	return result, nil
}

func (p *Pipeline) prepareSource(ctx context.Context, run execution.Run, item source) error {
	q := pipelinedb.New(p.pool)
	download, err := stage(ctx, p, q, run, item, "extract", func(ctx context.Context) (artifact.Artifact, metadata, error) {
		file, reused, err := p.extract(ctx, q, run, item)
		return file, metadata{"size_bytes": file.Size, "reused": reused}, err
	})
	if err != nil {
		return err
	}
	file, err := stage(ctx, p, q, run, item, "persist", func(ctx context.Context) (*os.File, metadata, error) {
		file, err := p.persist(ctx, run, item, download)
		return file, metadata{"digest": hex.EncodeToString(download.Digest[:]), "size_bytes": download.Size}, err
	})
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	dir, err := os.MkdirTemp(p.limits.WorkDir, "reference-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	transformed, err := stage(ctx, p, q, run, item, "transform", func(ctx context.Context) (*os.File, metadata, error) {
		output, err := p.transform(ctx, dir, file, download.Size, item.config)
		return output, nil, err
	})
	if err != nil {
		return err
	}
	defer func() { _ = transformed.Close() }()
	_, err = stage(ctx, p, q, run, item, "stage", func(ctx context.Context) (int64, metadata, error) {
		rows, err := spatial.Stage(ctx, p.pool, transformed, spatial.StageOptions{
			ExecutionID: run.ID, Attempt: run.Attempt, SourceOrdinal: item.ordinal,
			ClipToState: item.config.ClipToState, Keep: item.config.Keep, FieldMapping: item.config.FieldMapping,
		})
		return rows, metadata{"rows": rows}, err
	})
	return err
}

func (p *Pipeline) extract(ctx context.Context, q *pipelinedb.Queries, run execution.Run, item source) (artifact.Artifact, bool, error) {
	checkpoint, err := q.GetCheckpoint(ctx, pipelinedb.GetCheckpointParams{ExecutionID: run.ID, SourceRevisionID: item.revision, SourcePart: item.part})
	if err == nil {
		result := artifact.Artifact{Digest: [32]byte(checkpoint.Digest), Size: checkpoint.SizeBytes}
		file, err := p.store.OpenVerified(ctx, result)
		if err != nil {
			return artifact.Artifact{}, false, err
		}
		return result, true, file.Close()
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return artifact.Artifact{}, false, err
	}

	client, err := acquisition.NewHTTP(item.hosts, p.limits.HTTP)
	if err != nil {
		return artifact.Artifact{}, false, err
	}
	client = client.WithPermit(p.providerPermit(item.provider, item.minSpacing))
	defer client.Close()
	if item.config.Adapter == registry.ArcGIS {
		policy := p.limits.ArcGIS
		if item.config.PageSize > 0 {
			policy.PageSize = item.config.PageSize
		}
		result, err := client.AcquireArcGIS(ctx, item.config.Endpoint, policy, p.store)
		return result.Artifact, false, err
	}
	if item.config.Adapter == registry.GoAnywhere {
		result, err := client.AcquireShare(ctx, item.config.Endpoint, item.config.ArchiveMember, p.store)
		return result.Artifact, false, err
	}
	result, err := client.Acquire(ctx, item.config.Endpoint, p.store)
	return result.Artifact, false, err
}

func (p *Pipeline) persist(ctx context.Context, run execution.Run, item source, result artifact.Artifact) (*os.File, error) {
	file, err := p.store.OpenVerified(ctx, result)
	if err != nil {
		return nil, err
	}
	if err := p.saveCheckpoint(ctx, run, item, result); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

func (p *Pipeline) saveCheckpoint(ctx context.Context, run execution.Run, item source, result artifact.Artifact) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := pipelinedb.New(tx)
	manifest, err := json.Marshal(metadata{"sha256": hex.EncodeToString(result.Digest[:]), "size": result.Size})
	if err != nil {
		return err
	}
	if err := q.RegisterArtifact(ctx, pipelinedb.RegisterArtifactParams{Digest: result.Digest[:], SizeBytes: result.Size, Manifest: manifest}); err != nil {
		return err
	}
	if err := q.SaveCheckpoint(ctx, pipelinedb.SaveCheckpointParams{
		ExecutionID: run.ID, SourceRevisionID: item.revision, ArtifactDigest: result.Digest[:], SourcePart: item.part,
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (p *Pipeline) transform(ctx context.Context, directory string, file *os.File, size int64, config registry.Config) (*os.File, error) {
	driver := config.Format
	if config.Adapter == registry.ArcGIS {
		driver = "ESRIJSON"
	}
	var magic [4]byte
	if _, err := file.ReadAt(magic[:], 0); err != nil {
		return nil, err
	}
	var dataset string
	if string(magic[:2]) == "PK" {
		names, err := spatial.ExtractZIP(ctx, file, size, directory, spatial.ZipLimits{Entries: p.limits.ArchiveFiles, Bytes: p.limits.ExtractBytes})
		if err != nil {
			return nil, err
		}
		member := config.ArchiveMember
		if config.Adapter == registry.GoAnywhere {
			member = ""
			if config.Layer != "" && config.Format == "ESRI Shapefile" {
				member = config.Layer + ".shp"
			}
		}
		selected, err := spatial.SelectDataset(names, driver, member)
		if err != nil {
			return nil, err
		}
		dataset = filepath.Join(directory, filepath.FromSlash(selected))
	} else {
		extension := map[string]string{"ESRIJSON": ".json", "GeoJSON": ".geojson", "GPKG": ".gpkg", "FlatGeobuf": ".fgb", "OSM": ".pbf"}
		if extension[driver] == "" {
			return nil, errors.New("source requires an archive")
		}
		dataset = filepath.Join(directory, "input"+extension[driver])
		local, err := os.OpenFile(dataset, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		_, copyErr := io.Copy(local, file)
		if err := errors.Join(copyErr, local.Close()); err != nil {
			return nil, err
		}
	}
	output, err := os.CreateTemp(directory, "features-")
	if err != nil {
		return nil, err
	}
	if err := spatial.Transform(ctx, p.limits.OGRBinary, dataset, driver, config.Layer, p.limits.FeatureBytes, output); err != nil {
		_ = output.Close()
		return nil, err
	}
	if _, err := output.Seek(0, io.SeekStart); err != nil {
		_ = output.Close()
		return nil, err
	}
	return output, nil
}

func stage[T any](ctx context.Context, p *Pipeline, q *pipelinedb.Queries, run execution.Run, item source, name string, work func(context.Context) (T, metadata, error)) (T, error) {
	var zero T
	ctx, span := otel.Tracer("atlas/pipeline").Start(ctx, "reference."+name)
	defer span.End()
	traceID := span.SpanContext().TraceID()
	trace := pgtype.Text{String: traceID.String(), Valid: traceID.IsValid()}
	input, err := json.Marshal(metadata{"dataset_id": run.DatasetID, "state": run.State, "source_revision_id": item.revision, "source_part": item.part})
	if err != nil {
		return zero, err
	}
	id, err := q.StartStage(ctx, pipelinedb.StartStageParams{
		ExecutionID: run.ID, Stage: name, Attempt: run.Attempt, Input: input, TraceID: trace, SourceOrdinal: item.ordinal,
	})
	if err != nil {
		return zero, err
	}
	start := time.Now()
	value, output, err := work(ctx)
	status, category := stageStatus(ctx, name, err)
	attrs := metric.WithAttributes(attribute.String("stage", name), attribute.String("status", status))
	p.stages.Add(ctx, 1, attrs)
	p.duration.Record(ctx, time.Since(start).Seconds(), attrs)
	level := slog.LevelInfo
	if err != nil {
		level = slog.LevelWarn
		span.SetStatus(codes.Error, category.String)
	}
	p.logger.Log(ctx, level, "reference_stage_finished", "stage", name, "status", status, "failure_category", category.String,
		"run_id", run.ID, "dataset_id", run.DatasetID, "state", run.State, "attempt", run.Attempt,
		"provider_id", item.provider, "source_id", item.id, "source_revision_id", item.revision, "source_part", item.part, "adapter", item.config.Adapter,
		"duration_ms", time.Since(start).Milliseconds(), "trace_id", trace.String, "result", output)

	var encoded []byte
	if output != nil {
		encoded, _ = json.Marshal(output)
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if finishErr := q.FinishStage(finish, pipelinedb.FinishStageParams{
		ID: id, Status: status, Output: encoded, FailureCategory: category,
	}); finishErr != nil {
		if err == nil {
			if file, ok := any(value).(io.Closer); ok {
				_ = file.Close()
			}
		}
		return zero, errors.Join(err, finishErr)
	}
	return value, err
}

func stageStatus(ctx context.Context, name string, err error) (string, pgtype.Text) {
	switch {
	case err == nil:
		return "succeeded", pgtype.Text{}
	case errors.Is(ctx.Err(), context.Canceled):
		return "canceled", pgtype.Text{String: "cancellation", Valid: true}
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "failed", pgtype.Text{String: "deadline_expiration", Valid: true}
	}
	var failure *acquisition.Failure
	if errors.As(err, &failure) {
		return "failed", pgtype.Text{String: string(failure.Kind), Valid: true}
	}
	category := fmt.Sprintf("%s_failure", strings.TrimSpace(name))
	if errors.Is(err, spatial.ErrValidation) {
		category = "validation_failure"
	}
	return "failed", pgtype.Text{String: category, Valid: true}
}

func (p *Pipeline) counties(ctx context.Context, state string) ([]string, error) {
	// countyfp is an inherited dynamic TIGER publication column.
	rows, err := p.pool.Query(ctx, `
		SELECT DISTINCT lpad(countyfp::text, 3, '0') AS code
		FROM boundaries.counties WHERE state=$1 AND countyfp IS NOT NULL ORDER BY code
	`, state)
	if err != nil {
		return nil, errors.New("published county boundaries are required for this source")
	}
	counties, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(counties) == 0 {
		return nil, errors.New("published county boundaries are required for this source")
	}
	return counties, nil
}
