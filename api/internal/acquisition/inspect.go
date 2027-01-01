package acquisition

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
)

// AcquireSample uses the load transport and provider permits. Service queries
// request just one feature to avoid paginating an entire layer for inspection.
func (h *HTTP) AcquireSample(ctx context.Context, source registry.Retrieval, maxPageBytes int64, store *artifact.Store) (artifact.Artifact, error) {
	if store == nil {
		return artifact.Artifact{}, &Failure{Kind: InvalidRequest}
	}
	switch source.Adapter {
	case registry.DirectHTTP:
		result, err := h.Acquire(ctx, source.Endpoint, store)
		return result.Artifact, err
	case registry.GoAnywhere:
		result, err := h.AcquireShare(ctx, source.Endpoint, source.ArchiveMember, store)
		return result.Artifact, err
	}
	if err := h.validate(source.Endpoint); err != nil {
		return artifact.Artifact{}, err
	}
	endpoint, err := url.Parse(source.Endpoint)
	if err != nil {
		return artifact.Artifact{}, &Failure{Kind: InvalidRequest}
	}
	switch source.Adapter {
	case registry.ArcGIS:
		return h.arcGISSample(ctx, endpoint, maxPageBytes, store)
	case registry.WFS:
		if source.Layer == "" {
			return artifact.Artifact{}, &Failure{Kind: InvalidRequest}
		}
		endpoint.RawQuery = url.Values{
			"service": {"WFS"}, "version": {"1.1.0"}, "request": {"GetFeature"},
			"typeName": {source.Layer}, "maxFeatures": {"1"},
		}.Encode()
		sample, _, err := retry(ctx, h.policy, func() (artifact.Artifact, *Failure) {
			return h.wfsFeatures(ctx, endpoint.String(), 1, store, false)
		})
		return sample, err
	default:
		return artifact.Artifact{}, &Failure{Kind: InvalidRequest}
	}
}

func (h *HTTP) arcGISSample(ctx context.Context, endpoint *url.URL, maxPageBytes int64, store *artifact.Store) (artifact.Artifact, error) {
	query, err := registry.ArcGISQuery(endpoint.RawQuery)
	if err != nil || !registry.ValidArcGISPath(endpoint.Path) || maxPageBytes < 1 || maxPageBytes > 128<<20 {
		return artifact.Artifact{}, &Failure{Kind: InvalidRequest}
	}
	query.Del("orderByFields")
	query.Set("resultRecordCount", "1")
	query.Set("f", "json")
	query.Set("returnGeometry", "true")
	if query.Get("where") == "" {
		query.Set("where", "1=1")
	}
	if query.Get("outFields") == "" {
		query.Set("outFields", "*")
	}
	var raw json.RawMessage
	if err := h.arcGISRequest(ctx, endpoint, query, min(maxPageBytes, store.Limit()), &raw); err != nil {
		return artifact.Artifact{}, err
	}
	var page arcGISPage
	if json.Unmarshal(raw, &page) != nil || len(page.Features) != 1 || len(page.Transform) > 0 {
		return artifact.Artifact{}, &Failure{Kind: InvalidResponse}
	}
	file, err := store.Persist(ctx, h.download(bytes.NewReader(raw), int64(len(raw))))
	if err != nil {
		return artifact.Artifact{}, classify(ctx, err)
	}
	return file, nil
}
