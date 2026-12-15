package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/inspection"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/pipeline/pipelinedb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/spatial"
)

// Inspect keeps only complete, strongly versioned HTTP files eligible for reuse.
// Service samples and share sessions never become a standing load cache.
func (p *Pipeline) Inspect(ctx context.Context, request inspection.Request, progress inspection.Progress) (inspection.Result, error) {
	config, err := request.Config.ResolveInspection(request.State)
	if err != nil {
		return inspection.Result{}, err
	}
	raw, err := pipelinedb.New(p.pool).InspectionProvider(ctx, request.ProviderID)
	if err != nil {
		return inspection.Result{}, err
	}
	var policy struct {
		AllowedHosts     []string `json:"allowed_hosts"`
		MinSpacingMillis int64    `json:"minimum_spacing_millis"`
	}
	if json.Unmarshal(raw, &policy) != nil || policy.MinSpacingMillis < 0 || policy.MinSpacingMillis > 60000 {
		return inspection.Result{}, errors.New("invalid source provider policy")
	}
	client, err := acquisition.NewHTTP(policy.AllowedHosts, p.limits.HTTP)
	if err != nil {
		return inspection.Result{}, err
	}
	defer client.Close()
	client = client.WithPermit(p.ProviderPermit(request.ProviderID, time.Duration(max(policy.MinSpacingMillis, 1000))*time.Millisecond))
	if progress != nil {
		progress("downloading", 0, -1)
		client.Progress = func(done, total int64) { progress("downloading", done, total) }
	}

	dir, err := os.MkdirTemp(p.limits.WorkDir, "reference-check-")
	if err != nil {
		return inspection.Result{}, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	limit := p.store.Limit()
	if config.Adapter == registry.WFS || config.Adapter == registry.ArcGIS {
		limit = min(limit, p.limits.ArcGIS.MaxPageBytes)
	}
	item := source{provider: request.ProviderID, hosts: policy.AllowedHosts, config: config}
	store := p.store
	var download acquired
	if config.Adapter == registry.DirectHTTP {
		lease, err := p.leaseResource(ctx, item)
		if err != nil {
			return inspection.Result{}, err
		}
		defer lease.close()
		var hit bool
		download, hit, err = p.reuseResource(ctx, pipelinedb.New(p.pool), execution.Run{State: request.State}, item, client.CheckVersion)
		if err != nil {
			return inspection.Result{}, err
		}
		if !hit {
			result, err := client.Acquire(ctx, config.Endpoint, store)
			if err != nil {
				return inspection.Result{}, err
			}
			download = directResult(result)
		}
	} else {
		store, err = artifact.New(filepath.Join(dir, "download"), limit)
		if err != nil {
			return inspection.Result{}, err
		}
		defer func() { _ = store.Close() }()
		download.Artifact, err = client.AcquireSample(ctx, config.Retrieval, p.limits.ArcGIS.MaxPageBytes, store)
		if err != nil {
			return inspection.Result{}, err
		}
	}
	sample := download.Artifact
	if progress != nil {
		progress("downloading", sample.Size, sample.Size)
	}
	file, err := store.OpenVerified(ctx, sample)
	if err != nil {
		return inspection.Result{}, err
	}
	defer func() { _ = file.Close() }()
	if config.Adapter == registry.DirectHTTP {
		if err := validateEnvelope(file, config.Endpoint); err != nil {
			return inspection.Result{}, err
		}
	}
	dataset := filepath.Join(dir, "dataset")
	if err := os.Mkdir(dataset, 0o700); err != nil {
		return inspection.Result{}, err
	}
	hint, member := config.Format, config.ArchiveMember
	switch config.Adapter {
	case registry.GoAnywhere:
		member = ""
	case registry.ArcGIS:
		hint, member = "ESRIJSON", ""
	case registry.WFS:
		hint, member = "GML", ""
	}
	binary := filepath.Join(filepath.Dir(p.limits.OGRBinary), "ogrinfo")
	limits := spatial.ZipLimits{Entries: p.limits.ArchiveFiles, Bytes: p.limits.ExtractBytes}
	result, err := spatial.Inspect(ctx, binary, dataset, file, sample.Size, hint, member, limits, progress)
	if err != nil {
		return inspection.Result{}, err
	}
	if config.Adapter == registry.WFS {
		if len(result.Layers) != 1 {
			return inspection.Result{}, &acquisition.Failure{Kind: acquisition.InvalidResponse}
		}
		result.Format = "WFS"
		result.Layers[0].Name = config.Layer
	}
	if err := p.saveDraft(ctx, item, request.State, download); err != nil {
		return inspection.Result{}, err
	}
	return result, nil
}
