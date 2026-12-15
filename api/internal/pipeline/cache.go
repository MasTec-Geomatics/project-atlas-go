package pipeline

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/pipeline/pipelinedb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/spatial/spatialdb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (item source) shareable() bool {
	return item.config.Adapter == registry.DirectHTTP || item.config.Adapter == registry.GoAnywhere
}

// Identify bytes, not the consuming layer. Keep escaped paths and query order
// intact. An allowlist change cannot grant access to an earlier download.
func (item source) resourceKey() [32]byte {
	endpoint := item.config.Endpoint
	if u, err := url.Parse(endpoint); err == nil && (u.Port() == "" || u.Port() == "443") {
		u.Host = strings.ToLower(u.Hostname())
		if u.Path == "" {
			u.Path = "/"
		}
		endpoint = u.String()
	}
	member := ""
	if item.config.Adapter == registry.GoAnywhere {
		member = item.config.ArchiveMember
	}
	hosts := slices.Clone(item.hosts)
	slices.Sort(hosts)
	data, _ := json.Marshal([]any{item.provider, hosts, item.config.Adapter, endpoint, member})
	return sha256.Sum256(data)
}

type resourceLease struct {
	volume   *os.File
	transfer *os.File
}

func (l *resourceLease) releaseTransfer() {
	if l.transfer != nil {
		_ = l.transfer.Close()
		l.transfer = nil
	}
}

func (l *resourceLease) close() {
	l.releaseTransfer()
	_ = l.volume.Close()
}

// Hold the lease across waiting, acquisition and validation. Waiters never
// consume a database session or provider permit while the owner is busy.
func (p *Pipeline) leaseResource(ctx context.Context, item source) (*resourceLease, error) {
	lease, err := p.store.Lease(ctx)
	if err != nil {
		return nil, err
	}
	var lock *os.File
	if item.shareable() {
		lock, err = p.store.LockResource(ctx, item.resourceKey())
		if err != nil {
			_ = lease.Close()
			return nil, err
		}
	}
	return &resourceLease{volume: lease, transfer: lock}, nil
}

// Prune is called by the existing worker reconciliation loop. Expired
// files are reclaimed only when no worker is consuming this volume.
func (p *Pipeline) Prune(ctx context.Context) {
	if p.limits.ArtifactRetention <= 0 || p.limits.ArtifactCacheBytes <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := p.store.Prune(ctx, p.limits.ArtifactRetention, p.limits.ArtifactCacheBytes, func() ([][]byte, error) {
		return pipelinedb.New(p.pool).RecoveryArtifacts(ctx)
	}); err != nil {
		p.logger.WarnContext(ctx, "artifact cleanup deferred")
	}
}

// An HTTP 200 can still be a login page. ZIP CRC, member and path validation
// occur during extraction and must succeed before any checkpoint is written.
func validateEnvelope(file *os.File, endpoint string) error {
	var prefix [512]byte
	n, err := file.ReadAt(prefix[:], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	data := prefix[:n]
	u, err := url.Parse(endpoint)
	if err != nil || n == 0 || strings.HasPrefix(http.DetectContentType(data), "text/html") ||
		(strings.HasSuffix(strings.ToLower(u.Path), ".zip") && !bytes.HasPrefix(data, []byte("PK\x03\x04"))) {
		return &acquisition.Failure{Kind: acquisition.InvalidResponse}
	}
	return nil
}

func directResult(result acquisition.Result) acquired {
	modified, _ := http.ParseTime(result.LastModified)
	return acquired{Artifact: result.Artifact, etag: result.ETag, modified: modified, fresh: true}
}

func (p *Pipeline) reuseResource(ctx context.Context, q *pipelinedb.Queries, run execution.Run, item source, check func(context.Context, string, string) (acquisition.HTTPVersion, error)) (acquired, bool, error) {
	key := item.resourceKey()
	cache, err := q.ReadResource(ctx, pipelinedb.ReadResourceParams{ResourceDigest: key[:], ExecutionID: run.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		// Revision-scoped entries predate the resource index. Consult only
		// on a genuine miss so a changed version never triggers two probes.
		if run.ID != 0 && item.config.Adapter == registry.DirectHTTP {
			result, hit := p.reuseHTTP(ctx, q, check, item)
			return result, hit, nil
		}
		return acquired{}, false, nil
	}
	if err != nil {
		return acquired{}, false, err
	}
	if cache.DraftState.Valid && cache.DraftState.String != run.State {
		return acquired{}, false, nil
	}
	result := acquired{Artifact: artifact.Artifact{Digest: [32]byte(cache.Digest), Size: cache.SizeBytes}, etag: cache.StrongEtag.String, modified: cache.LastModified.Time}
	// Unversioned shares and files may satisfy already submitted work only.
	// A draft is always revalidated, even for a concurrent submission.
	if result.etag != "" {
		version, err := check(ctx, item.config.Endpoint, result.etag)
		if err != nil || version.Change != "unchanged" || version.ETag != result.etag {
			return acquired{}, false, nil
		}
		if !version.LastModified.IsZero() {
			result.modified = version.LastModified
		}
	} else if !cache.Pending || cache.DraftState.Valid {
		return acquired{}, false, nil
	}
	file, err := p.store.OpenVerified(ctx, result.Artifact)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, artifact.ErrCorrupt) {
		return acquired{}, false, nil
	}
	if err != nil {
		return acquired{}, false, err
	}
	return result, true, file.Close()
}

func registerArtifact(ctx context.Context, q *pipelinedb.Queries, result acquired) error {
	manifest, err := json.Marshal(metadata{"sha256": hex.EncodeToString(result.Digest[:]), "size": result.Size})
	if err != nil {
		return err
	}
	return q.RegisterArtifact(ctx, pipelinedb.RegisterArtifactParams{Digest: result.Digest[:], SizeBytes: result.Size, Manifest: manifest})
}

func saveResource(ctx context.Context, q *pipelinedb.Queries, item source, draftState string, result acquired) error {
	key := item.resourceKey()
	return q.SaveResource(ctx, pipelinedb.SaveResourceParams{
		ResourceDigest: key[:], ArtifactDigest: result.Digest[:], DraftState: pgtype.Text{String: draftState, Valid: draftState != ""},
		StrongEtag:   pgtype.Text{String: result.etag, Valid: result.etag != ""},
		LastModified: pgtype.Timestamptz{Time: result.modified, Valid: !result.modified.IsZero()},
	})
}

func (p *Pipeline) saveDraft(ctx context.Context, item source, state string, result acquired) error {
	if result.etag == "" || !result.fresh || item.config.Adapter != registry.DirectHTTP {
		return nil
	}
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		q := pipelinedb.New(tx)
		if err := registerArtifact(ctx, q, result); err != nil {
			return err
		}
		return saveResource(ctx, q, item, state, result)
	})
}

// Drop lookup hints for rejected bytes, never the shared file or another
// execution's checkpoint. Only the current owner can change recovery state.
func (p *Pipeline) invalidate(ctx context.Context, run execution.Run, item source, result acquired) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if _, err := spatialdb.New(tx).LockStagingOwner(ctx, spatialdb.LockStagingOwnerParams{ID: run.ID, OwnerAttempt: run.Attempt}); err != nil {
			return err
		}
		q := pipelinedb.New(tx)
		if err := q.InvalidateCheckpoint(ctx, pipelinedb.InvalidateCheckpointParams{ExecutionID: run.ID, SourceRevisionID: item.revision, SourcePart: item.part, ArtifactDigest: result.Digest[:]}); err != nil {
			return err
		}
		key := item.resourceKey()
		if err := q.InvalidateResource(ctx, pipelinedb.InvalidateResourceParams{ResourceDigest: key[:], ArtifactDigest: result.Digest[:]}); err != nil {
			return err
		}
		endpoint := sha256.Sum256([]byte(item.config.Endpoint))
		return q.InvalidateHTTPCache(ctx, pipelinedb.InvalidateHTTPCacheParams{SourceRevisionID: item.revision, EndpointDigest: endpoint[:], ArtifactDigest: result.Digest[:]})
	})
}
