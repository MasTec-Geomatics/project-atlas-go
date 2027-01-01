package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/pipeline/pipelinedb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/spatial"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/spatial/spatialdb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

type Limits struct {
	ArtifactRetention  time.Duration
	ArtifactCacheBytes int64
	WorkDir            string
	OGRBinary          string
	ExtractBytes       int64
	FeatureBytes       int64
	ArchiveFiles       int
	ArcGIS             acquisition.ArcGISPolicy
	HTTP               acquisition.Policy
}

type Pipeline struct {
	pool         *pgxpool.Pool
	providerPool *pgxpool.Pool
	cooldownCtx  context.Context
	stopCooldown context.CancelFunc
	store        *artifact.Store
	logger       *slog.Logger
	limits       Limits
	stages       metric.Int64Counter
	duration     metric.Float64Histogram
}

func New(ctx context.Context, pool *pgxpool.Pool, store *artifact.Store, logger *slog.Logger, limits Limits) (*Pipeline, error) {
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
	// Session advisory locks span provider waits and response reads. Keep those
	// sessions separate so River and stage updates can always use the worker pool.
	cfg := pool.Config()
	cfg.MinConns, cfg.MinIdleConns = 0, 0
	providerPool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	cooldownCtx, stopCooldown := context.WithCancel(context.Background())
	return &Pipeline{
		cooldownCtx: cooldownCtx, stopCooldown: stopCooldown,
		pool: pool, providerPool: providerPool, store: store, logger: logger,
		limits: limits, stages: count, duration: duration,
	}, nil
}

// Close releases provider sessions after workers drain. The caller owns the worker pool.
func (p *Pipeline) Close() {
	p.stopCooldown()
	p.providerPool.Close()
}

type source struct {
	optionalLayer    bool
	largeFeatures    bool
	makeValid        bool
	extent           *spatial.Extent
	wfsShorthandBBox bool
	bounds           *[4]float64
	revision         int64
	id               int64
	provider         int64
	ordinal          int32
	part             string
	config           registry.Config
	hosts            []string
	minSpacing       time.Duration
}

type metadata map[string]any

type acquired struct {
	artifact.Artifact
	empty    bool
	etag     string
	modified time.Time
	fresh    bool
}

func (p *Pipeline) Prepare(ctx context.Context, run execution.Run) (execution.Publish, error) {
	q := pipelinedb.New(p.pool)
	var extent *spatial.Extent
	planned, err := stage(ctx, p, q, run, source{}, "plan", func(ctx context.Context, _ *stageProgress) ([]source, metadata, error) {
		sources, err := p.plan(ctx, run)
		if err == nil && slices.ContainsFunc(sources, func(s source) bool {
			return s.config.Adapter == registry.DirectHTTP || s.config.Adapter == registry.ArcGIS
		}) {
			extent, err = spatial.FederalExtent(ctx, p.pool, run.ID, run.Attempt)
		}
		return sources, metadata{"sources": len(sources)}, err
	})
	if err != nil {
		return nil, err
	}
	empty := false
	matched := make(map[int64]bool)
	for _, item := range planned {
		if item.config.Adapter == registry.DirectHTTP || item.config.Adapter == registry.ArcGIS {
			item.extent = extent
		}
		if item.config.Adapter == registry.ArcGIS && extent != nil {
			// Keep checkpoints scoped to the envelope even when the state expands between attempts.
			item.part = fmt.Sprintf("%s:%v", item.part, *extent)
		}
		if err := p.prepareSource(ctx, run, item); err != nil {
			if errors.Is(err, errVerifiedEmpty) {
				if len(planned) != 1 {
					return nil, &acquisition.Failure{Kind: acquisition.EmptyCoverage}
				}
				empty = true
				matched[item.revision] = true
				continue
			}
			if errors.Is(err, errMissingShareLayer) && item.optionalLayer {
				continue
			}
			return nil, err
		}
		matched[item.revision] = true
	}
	for _, item := range planned {
		if !matched[item.revision] {
			return nil, &acquisition.Failure{Kind: acquisition.Incomplete}
		}
	}
	// Commit the running stage before the publication transaction acquires
	// layer locks. Success commits with the slice. Failure recovery closes
	// the still-visible stage after rollback.
	id, err := startStage(ctx, q, run, source{}, "publish")
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, tx pgx.Tx) error {
		_, err := runStage(ctx, p, pipelinedb.New(tx), run, source{}, "publish", id, func(ctx context.Context, _ *stageProgress) (struct{}, metadata, error) {
			if extent != nil {
				if err := extent.Confirm(ctx, tx, run.State); err != nil {
					return struct{}{}, nil, err
				}
			}
			if err := confirmWFSPartitions(ctx, tx, run.State, planned); err != nil {
				return struct{}{}, nil, err
			}
			var publishErr error
			if !empty {
				publishErr = spatial.PublishState(ctx, tx, run.ID, run.Attempt)
			}
			if empty || errors.Is(publishErr, spatial.ErrOutsideCoverage) {
				// No replacement or publication record: a prior slice remains untouched.
				return struct{}{}, metadata{"empty": true, "publication": "skipped"}, nil
			}
			return struct{}{}, nil, publishErr
		})
		return err
	}, nil
}

type providerPolicy struct {
	RepairEndpoints           []string `json:"arcgis_make_valid_endpoints"`
	LargeFeatureEndpoints     []string `json:"arcgis_large_feature_endpoints"`
	AllowedHosts              []string `json:"allowed_hosts"`
	MinSpacingMillis          int64    `json:"minimum_spacing_millis"`
	USFWSHabitatLargeFeatures bool     `json:"usfws_habitat_large_features"`
	USPVDBMakeValid           bool     `json:"uspvdb_make_valid"`
	FAAClassAirspaceMakeValid bool     `json:"faa_class_airspace_make_valid"`
	FEMANFHLMakeValid         bool     `json:"fema_nfhl_make_valid"`
	SoilRepair                bool     `json:"soil_polygons_make_valid"`
	WFSShorthandBBox          bool     `json:"wfs_shorthand_bbox"`
}

func (p providerPolicy) geometryOptions(config registry.Config) (repair, large bool) {
	if config.Adapter == registry.WFS {
		return p.SoilRepair && acquisition.SoilPolygons(config.Endpoint, config.Layer), false
	}
	if config.Adapter != registry.ArcGIS {
		return p.USPVDBMakeValid && isSolarArchive(config), false
	}
	path, _, _ := strings.Cut(config.Endpoint, "?")
	repair = slices.Contains(p.RepairEndpoints, path) ||
		p.FAAClassAirspaceMakeValid && path == "https://services6.arcgis.com/ssFJjBXIUyZDrSYZ/arcgis/rest/services/Class_Airspace/FeatureServer/0/query" ||
		p.FEMANFHLMakeValid && path == "https://hazards.fema.gov/arcgis/rest/services/public/NFHL/MapServer/28/query"
	large = slices.Contains(p.LargeFeatureEndpoints, path) || p.USFWSHabitatLargeFeatures && habitatLayer(config)
	return repair, large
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
		if config.Adapter != registry.DirectHTTP && config.Adapter != registry.ArcGIS && config.Adapter != registry.GoAnywhere && config.Adapter != registry.WFS {
			return nil, errors.New("source adapter is not enabled for worker processing")
		}
		var policy providerPolicy
		if err := json.Unmarshal(revision.RequestPolicy, &policy); err != nil || len(policy.AllowedHosts) == 0 || policy.MinSpacingMillis < 0 || policy.MinSpacingMillis > 60000 {
			return nil, errors.New("invalid source provider policy")
		}
		if config.Adapter == registry.WFS {
			resolved, err := config.Resolve(run.State, "")
			if err != nil {
				return nil, err
			}
			partitions, err := wfsPartitions(ctx, p.pool, run.State)
			if err != nil {
				return nil, err
			}
			repair, _ := policy.geometryOptions(resolved)
			for _, bounds := range partitions {
				result = append(result, source{
					revision: revision.RevisionID, id: revision.SourceID, provider: revision.ProviderID,
					ordinal: int32(len(result) + 1), config: resolved, hosts: policy.AllowedHosts, bounds: &bounds, makeValid: repair, wfsShorthandBBox: policy.WFSShorthandBBox,
					part:       fmt.Sprintf("wfs:%g:%g:%g:%g", bounds[0], bounds[1], bounds[2], bounds[3]),
					minSpacing: time.Duration(max(policy.MinSpacingMillis, 1000)) * time.Millisecond,
				})
			}
			continue
		}
		parts := []string{""}
		listed := config.Adapter == registry.GoAnywhere && strings.Contains(config.ArchiveMember, "{county}") && !strings.Contains(config.Endpoint, "{county}")
		if config.Adapter == registry.GoAnywhere && config.RequiresCounty() {
			var err error
			if listed {
				parts, err = p.shareCounties(ctx, run.State, config, revision.ProviderID, policy.AllowedHosts, time.Duration(max(policy.MinSpacingMillis, 1000))*time.Millisecond)
			} else {
				parts, err = p.counties(ctx, run.State)
			}
			if err != nil {
				return nil, err
			}
		}
		for _, part := range parts {
			resolved, err := config.Resolve(run.State, part)
			if err != nil {
				return nil, err
			}
			repair, large := policy.geometryOptions(resolved)
			result = append(result, source{
				revision: revision.RevisionID, id: revision.SourceID, provider: revision.ProviderID,
				ordinal: int32(len(result) + 1), config: resolved, hosts: policy.AllowedHosts, part: part, optionalLayer: listed,
				largeFeatures: large, makeValid: repair,
				minSpacing: time.Duration(max(policy.MinSpacingMillis, 1000)) * time.Millisecond,
			})
		}
	}
	return result, nil
}

var errVerifiedEmpty = errors.New("verified empty selection")

func (p *Pipeline) prepareSource(ctx context.Context, run execution.Run, item source) error {
	lease, err := p.leaseResource(ctx, item)
	if err != nil {
		return err
	}
	defer lease.close()
	q := pipelinedb.New(p.pool)
	download, err := stage(ctx, p, q, run, item, "extract", func(ctx context.Context, progress *stageProgress) (acquired, metadata, error) {
		file, reused, err := p.extract(ctx, q, run, item, progress.bytes)
		if err == nil && !file.empty {
			progress.bytes(file.Size, file.Size)
		}
		return file, metadata{"size_bytes": file.Size, "reused": reused, "empty": file.empty}, err
	})
	if err != nil {
		return err
	}
	if download.empty {
		if item.config.Adapter == registry.ArcGIS {
			return errVerifiedEmpty
		}
		return nil
	}
	if !download.fresh {
		// A prior consumer validated these bytes. Allow other states to
		// transform concurrently while this reader pins the volume.
		lease.releaseTransfer()
	}
	file, err := stage(ctx, p, q, run, item, "persist", func(ctx context.Context, _ *stageProgress) (*os.File, metadata, error) {
		file, err := p.store.OpenVerified(ctx, download.Artifact)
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
	transformed, err := stage(ctx, p, q, run, item, "transform", func(ctx context.Context, progress *stageProgress) (*os.File, metadata, error) {
		if item.config.Adapter == registry.DirectHTTP {
			if err := validateEnvelope(file, item.config.Endpoint); err != nil {
				return nil, nil, err
			}
		}
		output, err := p.transform(ctx, dir, file, download.Size, item, progress)
		if item.optionalLayer && errors.Is(err, errMissingShareLayer) {
			return nil, metadata{"skipped": "missing_optional_layer"}, nil
		}
		if item.makeValid {
			return output, metadata{"make_valid": true}, err
		}
		return output, nil, err
	})
	if err != nil {
		if !download.fresh && ctx.Err() == nil {
			return errors.Join(err, p.invalidate(ctx, run, item, download))
		}
		return err
	}
	if transformed == nil {
		return errMissingShareLayer
	}
	defer func() { _ = transformed.Close() }()
	// Complete extraction, member validation and GDAL reading before making
	// any input eligible for replay or sharing.
	_, err = stage(ctx, p, q, run, item, "record", func(ctx context.Context, _ *stageProgress) (struct{}, metadata, error) {
		return struct{}{}, metadata{"operation": "artifact_checkpoint"}, p.saveCheckpoint(ctx, run, item, download)
	})
	if err != nil {
		return err
	}
	lease.releaseTransfer()
	count, err := stage(ctx, p, q, run, item, "stage", func(ctx context.Context, progress *stageProgress) (int64, metadata, error) {
		var partitionScope int64
		if item.bounds != nil {
			partitionScope = item.revision
		}
		info, err := transformed.Stat()
		if err != nil {
			return 0, nil, err
		}
		staged := io.TeeReader(transformed, progress.staging(info.Size()))
		rows, err := spatial.Stage(ctx, p.pool, staged, spatial.StageOptions{
			ExecutionID: run.ID, Attempt: run.Attempt, SourceOrdinal: item.ordinal,
			ClipToState: item.config.ClipToState, Keep: item.config.Keep, FieldMapping: item.config.FieldMapping, PartitionScope: partitionScope, LargeFeatures: item.largeFeatures,
			SoilPolygons: item.bounds != nil && acquisition.SoilPolygons(item.config.Endpoint, item.config.Layer),
		})
		if err == nil {
			progress.copying(100, 100)
		}
		return rows, metadata{"rows": rows}, err
	})
	if err == nil && count == 0 && item.extent != nil && isSolarArchive(item.config) && len(item.config.Keep) == 1 && slices.Equal(item.config.Keep["p_state"], []string{run.State}) {
		if _, err := transformed.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if solarStateAbsent(ctx, transformed, run.State) {
			return errVerifiedEmpty
		}
	}
	return err
}

func (p *Pipeline) extract(ctx context.Context, q *pipelinedb.Queries, run execution.Run, item source, report func(int64, int64)) (acquired, bool, error) {
	checkpoint, err := q.GetCheckpoint(ctx, pipelinedb.GetCheckpointParams{ExecutionID: run.ID, SourceRevisionID: item.revision, SourcePart: item.part})
	if err == nil {
		result := artifact.Artifact{Digest: [32]byte(checkpoint.Digest), Size: checkpoint.SizeBytes}
		file, err := p.store.OpenVerified(ctx, result)
		if err == nil {
			return acquired{Artifact: result, etag: checkpoint.StrongEtag.String, modified: checkpoint.LastModified.Time}, true, file.Close()
		}
		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, artifact.ErrCorrupt) {
			return acquired{}, false, err
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return acquired{}, false, err
	}

	client, err := acquisition.NewHTTP(item.hosts, p.limits.HTTP)
	if err != nil {
		return acquired{}, false, err
	}
	client = client.WithPermit(p.ProviderPermit(item.provider, item.minSpacing))
	client.Progress = report
	defer client.Close()
	if item.shareable() {
		if result, hit, err := p.reuseResource(ctx, q, run, item, client.CheckVersion); err != nil || hit {
			return result, hit, err
		}
	}
	switch item.config.Adapter {
	case registry.ArcGIS:
		policy := p.limits.ArcGIS
		policy.BoundingBox = (*[4]float64)(item.extent)
		if item.config.PageSize > 0 {
			policy.PageSize = item.config.PageSize
		}
		result, err := client.AcquireArcGIS(ctx, item.config.Endpoint, policy, p.store)
		return acquired{Artifact: result.Artifact, empty: err == nil && result.Features == 0, fresh: true}, false, err
	case registry.WFS:
		result, err := client.AcquireWFS(ctx, item.config.Endpoint, acquisition.WFSRequest{
			Version: "1.1.0", Layer: item.config.Layer, BoundingBox: *item.bounds, MaxFeatures: p.limits.ArcGIS.MaxFeatures, ShorthandBBox: item.wfsShorthandBBox,
		}, p.store)
		var failure *acquisition.Failure
		if errors.As(err, &failure) && failure.Kind == acquisition.EmptyCoverage {
			return acquired{empty: true}, false, nil
		}
		return acquired{Artifact: result, fresh: true}, false, err
	case registry.GoAnywhere:
		result, err := client.AcquireShare(ctx, item.config.Endpoint, item.config.ArchiveMember, p.store)
		return acquired{Artifact: result.Artifact, fresh: true}, false, err
	default:
		result, err := client.Acquire(ctx, item.config.Endpoint, p.store)
		return directResult(result), false, err
	}
}

func (p *Pipeline) reuseHTTP(ctx context.Context, q *pipelinedb.Queries, check func(context.Context, string, string) (acquisition.HTTPVersion, error), item source) (acquired, bool) {
	endpoint := sha256.Sum256([]byte(item.config.Endpoint))
	cache, err := q.ReadHTTPCache(ctx, pipelinedb.ReadHTTPCacheParams{SourceRevisionID: item.revision, EndpointDigest: endpoint[:]})
	if err != nil {
		return acquired{}, false
	}
	version, err := check(ctx, item.config.Endpoint, cache.StrongEtag)
	if err != nil || version.Change != "unchanged" || version.ETag != cache.StrongEtag {
		return acquired{}, false
	}
	result := artifact.Artifact{Digest: [32]byte(cache.Digest), Size: cache.SizeBytes}
	file, err := p.store.OpenVerified(ctx, result)
	if err != nil || file.Close() != nil {
		return acquired{}, false
	}
	return acquired{Artifact: result, etag: version.ETag, modified: version.LastModified}, true
}

func (p *Pipeline) saveCheckpoint(ctx context.Context, run execution.Run, item source, result acquired) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := pipelinedb.New(tx)
	// Checkpoint and cache writes must be fenced just like staged features.
	if _, err := spatialdb.New(tx).LockStagingOwner(ctx, spatialdb.LockStagingOwnerParams{ID: run.ID, OwnerAttempt: run.Attempt}); err != nil {
		return err
	}
	if err := registerArtifact(ctx, q, result); err != nil {
		return err
	}
	if result.fresh && item.shareable() {
		if err := saveResource(ctx, q, item, "", result); err != nil {
			return err
		}
	}
	if err := q.SaveCheckpoint(ctx, pipelinedb.SaveCheckpointParams{
		ExecutionID: run.ID, SourceRevisionID: item.revision, ArtifactDigest: result.Digest[:], SourcePart: item.part, StrongEtag: pgtype.Text{String: result.etag, Valid: result.etag != ""}, LastModified: pgtype.Timestamptz{Time: result.modified, Valid: !result.modified.IsZero()},
	}); err != nil {
		return err
	}
	if result.etag != "" && item.config.Adapter == registry.DirectHTTP {
		endpoint := sha256.Sum256([]byte(item.config.Endpoint))
		if err := q.UpdateHTTPCache(ctx, pipelinedb.UpdateHTTPCacheParams{
			SourceRevisionID: item.revision, EndpointDigest: endpoint[:], ArtifactDigest: result.Digest[:], StrongEtag: result.etag,
		}); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (p *Pipeline) transform(ctx context.Context, directory string, file *os.File, size int64, item source, progress *stageProgress) (*os.File, error) {
	config, extent := item.config, item.extent
	driver := config.Format
	layer := config.Layer
	switch config.Adapter {
	case registry.ArcGIS:
		driver = "ESRIJSON"
	case registry.WFS:
		driver = "GML"
		// The validated response holds exactly the requested WFS feature type.
		layer = ""
	}
	var magic [4]byte
	if _, err := file.ReadAt(magic[:], 0); err != nil {
		return nil, err
	}
	batchArcGIS := config.Adapter == registry.ArcGIS && size > spatial.ArcGISBatchBytes && layer == ""
	var dataset string
	if string(magic[:2]) == "PK" {
		names, err := spatial.ExtractZIPWithProgress(ctx, file, size, directory, spatial.ZipLimits{Entries: p.limits.ArchiveFiles, Bytes: p.limits.ExtractBytes}, progress.bytes)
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
		if missingShareLayer(names, config) {
			return nil, errMissingShareLayer
		}
		selected, err := spatial.SelectDataset(names, driver, member)
		if err != nil {
			return nil, err
		}
		dataset = filepath.Join(directory, filepath.FromSlash(selected))
	} else if !batchArcGIS {
		extension := map[string]string{"ESRIJSON": ".json", "GeoJSON": ".geojson", "GPKG": ".gpkg", "FlatGeobuf": ".fgb", "OSM": ".pbf", "GML": ".gml"}
		if extension[driver] == "" {
			return nil, errors.New("source requires an archive")
		}
		dataset = filepath.Join(directory, "input"+extension[driver])
		if err := spatial.CopyDataset(ctx, file, size, dataset); err != nil {
			return nil, err
		}
	}
	output, err := os.CreateTemp(directory, "features-")
	if err != nil {
		return nil, err
	}
	progress.transforming(0)
	counter := &byteCounter{report: progress.transforming}
	// Go must observe every feature write error before publication.
	sink := io.MultiWriter(output, counter)
	if batchArcGIS {
		err = spatial.TransformArcGISBatches(ctx, p.limits.OGRBinary, directory, file, size, p.limits.FeatureBytes, sink, item.makeValid)
	} else if isSolarArchive(config) {
		// Read all states so an empty p_state selection can be independently checked.
		err = spatial.TransformSolarArchive(ctx, p.limits.OGRBinary, dataset, p.limits.FeatureBytes, sink, item.makeValid)
	} else if item.wfsShorthandBBox || config.Adapter == registry.WFS && item.makeValid {
		err = spatial.TransformGML(ctx, p.limits.OGRBinary, dataset, p.limits.FeatureBytes, sink, item.wfsShorthandBBox, item.makeValid)
	} else if item.makeValid {
		err = spatial.TransformArcGISValid(ctx, p.limits.OGRBinary, dataset, p.limits.FeatureBytes, sink, extent)
	} else {
		err = spatial.TransformInExtent(ctx, p.limits.OGRBinary, dataset, driver, layer, p.limits.FeatureBytes, sink, extent, config.Keep)
	}
	if err != nil {
		_ = output.Close()
		return nil, err
	}
	if _, err := output.Seek(0, io.SeekStart); err != nil {
		_ = output.Close()
		return nil, err
	}
	return output, nil
}

func stage[T any](ctx context.Context, p *Pipeline, q *pipelinedb.Queries, run execution.Run, item source, name string, work func(context.Context, *stageProgress) (T, metadata, error)) (T, error) {
	var zero T
	id, err := startStage(ctx, q, run, item, name)
	if err != nil {
		return zero, err
	}
	return runStage(ctx, p, q, run, item, name, id, work)
}

func startStage(ctx context.Context, q *pipelinedb.Queries, run execution.Run, item source, name string) (int64, error) {
	traceID := trace.SpanContextFromContext(ctx).TraceID()
	trace := pgtype.Text{String: traceID.String(), Valid: traceID.IsValid()}
	input, err := json.Marshal(metadata{"dataset_id": run.DatasetID, "state": run.State, "source_revision_id": item.revision, "source_part": item.part})
	if err != nil {
		return 0, err
	}
	return q.StartStage(ctx, pipelinedb.StartStageParams{
		ExecutionID: run.ID, Stage: name, Attempt: run.Attempt, Input: input, TraceID: trace, SourceOrdinal: item.ordinal,
	})
}

func runStage[T any](ctx context.Context, p *Pipeline, q *pipelinedb.Queries, run execution.Run, item source, name string, id int64, work func(context.Context, *stageProgress) (T, metadata, error)) (T, error) {
	var zero T
	ctx, span := otel.Tracer("atlas/pipeline").Start(ctx, "reference."+name)
	defer span.End()
	start := time.Now()
	value, output, err := work(ctx, &stageProgress{ctx: ctx, q: q, id: id, logger: p.logger})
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
		"duration_ms", time.Since(start).Milliseconds(), "trace_id", span.SpanContext().TraceID().String(), "result", output)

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
	category := execution.FailureCategory(err, name+"_failure")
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

// A new outline can cover additional cells without changing its extent.
// Hold the same shared lock as spatial.Extent.Confirm through publication.
func confirmWFSPartitions(ctx context.Context, tx pgx.Tx, state string, planned []source) error {
	byRevision := make(map[int64][][4]float64)
	for _, item := range planned {
		if item.bounds != nil {
			byRevision[item.revision] = append(byRevision[item.revision], *item.bounds)
		}
	}
	if len(byRevision) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared(hashtext('boundaries.states'))"); err != nil {
		return err
	}
	current, err := wfsPartitions(ctx, tx, state)
	if err != nil {
		return err
	}
	for _, cells := range byRevision {
		if !slices.Equal(cells, current) {
			return fmt.Errorf("%w: state WFS partitions changed during acquisition", spatial.ErrValidation)
		}
	}
	return nil
}

func wfsPartitions(ctx context.Context, db pipelinedb.DBTX, state string) ([][4]float64, error) {
	// Use the published state boundary and a bounded grid. Each half-degree
	// square is under the inherited soil provider’s documented area cap.
	// Alaska needs more than 1,500 cells. Fetch one extra to detect overflow.
	const maxPartitions = 2048
	rows, err := db.Query(ctx, `
        WITH outline AS (
		    SELECT ST_Union(geom) AS geom FROM boundaries.states WHERE state=$1
		)
		SELECT greatest(ST_XMin(grid.geom),ST_XMin(outline.geom)),
               greatest(ST_YMin(grid.geom),ST_YMin(outline.geom)),
               least(ST_XMax(grid.geom),ST_XMax(outline.geom)),
               least(ST_YMax(grid.geom),ST_YMax(outline.geom))
		FROM outline CROSS JOIN LATERAL ST_SquareGrid(0.5, outline.geom) grid
		WHERE ST_Intersects(outline.geom, grid.geom) AND NOT ST_Touches(outline.geom, grid.geom)
		  AND ST_XMin(grid.geom) >= -180 AND ST_XMax(grid.geom) <= 180
		  AND ST_YMin(grid.geom) >= -90 AND ST_YMax(grid.geom) <= 90
		ORDER BY grid.i, grid.j LIMIT $2
	`, state, maxPartitions+1)
	if err != nil {
		return nil, errors.New("published state boundary is required for WFS partitioning")
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) ([4]float64, error) {
		var bounds [4]float64
		err := row.Scan(&bounds[0], &bounds[1], &bounds[2], &bounds[3])
		return bounds, err
	})
	if len(out) > maxPartitions {
		return nil, &acquisition.Failure{Kind: acquisition.WFSPartitionLimit}
	}
	if err != nil || len(out) == 0 {
		return nil, errors.New("state outline does not yield a bounded WFS partition plan")
	}
	return out, nil
}

// The habitat flag is restricted to these two layers on the shared host.
func habitatLayer(c registry.Config) bool {
	const prefix = "https://services.arcgis.com/QVENGdaPbd4LUkLV/arcgis/rest/services/USFWS_Critical_Habitat/FeatureServer/"
	path, _, _ := strings.Cut(c.Endpoint, "?")
	return c.Adapter == registry.ArcGIS && (path == prefix+"0/query" || path == prefix+"2/query")
}
