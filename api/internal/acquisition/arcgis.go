package acquisition

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
)

type ArcGISPolicy struct {
	BoundingBox  *[4]float64
	PageSize     int
	MaxFeatures  int
	MaxPageBytes int64
}

type ArcGISResult struct {
	Artifact artifact.Artifact
	Features int
}

type arcGISIDs struct {
	ExceededTransferLimit bool    `json:"exceededTransferLimit"`
	ObjectIDField         string  `json:"objectIdFieldName"`
	IDs                   []int64 `json:"objectIds"`
}

type arcGISSchema struct {
	GeometryType     string          `json:"geometryType"`
	SpatialReference json.RawMessage `json:"spatialReference"`
	Fields           json.RawMessage `json:"fields"`
}

type arcGISPage struct {
	Transform json.RawMessage `json:"transform"`
	arcGISSchema
	Features              []json.RawMessage `json:"features"`
	ExceededTransferLimit bool              `json:"exceededTransferLimit"`
}

func (h *HTTP) AcquireArcGIS(ctx context.Context, rawURL string, policy ArcGISPolicy, store *artifact.Store) (ArcGISResult, error) {
	if policy.PageSize < 1 || policy.PageSize > 10000 || policy.MaxFeatures < 1 ||
		policy.MaxPageBytes < 1 || policy.MaxPageBytes > 128<<20 || store == nil {
		return ArcGISResult{}, &Failure{Kind: InvalidRequest}
	}
	if err := h.validate(rawURL); err != nil {
		return ArcGISResult{}, err
	}
	endpoint, err := url.Parse(rawURL)
	if err != nil || !registry.ValidArcGISPath(endpoint.Path) {
		return ArcGISResult{}, &Failure{Kind: InvalidRequest}
	}
	base, err := registry.ArcGISQuery(endpoint.RawQuery)
	if err != nil {
		return ArcGISResult{}, &Failure{Kind: InvalidRequest}
	}
	base.Del("resultRecordCount")
	base.Del("orderByFields")
	base.Set("f", "json")
	if base.Get("where") == "" {
		base.Set("where", "1=1")
	}
	if policy.BoundingBox != nil {
		envelope, err := wfsBounds(*policy.BoundingBox, true)
		if err != nil {
			return ArcGISResult{}, err
		}
		base.Set("geometry", envelope)
		base.Set("geometryType", "esriGeometryEnvelope")
		base.Set("inSR", "4326")
		base.Set("spatialRel", "esriSpatialRelIntersects")
	}
	indexQuery := cloneQuery(base)
	indexQuery.Del("outFields")
	indexQuery.Set("returnCountOnly", "true")
	var count struct {
		Count *int `json:"count"`
	}
	if err := h.arcGISRequest(ctx, endpoint, indexQuery, policy.MaxPageBytes, &count); err != nil {
		return ArcGISResult{}, err
	}
	if count.Count == nil || *count.Count < 0 || *count.Count > policy.MaxFeatures {
		return ArcGISResult{}, &Failure{Kind: Incomplete, Detail: "arcgis_count_invalid"}
	}

	indexQuery.Del("returnCountOnly")
	indexQuery.Set("returnIdsOnly", "true")
	var index arcGISIDs
	if err := h.arcGISRequest(ctx, endpoint, indexQuery, policy.MaxPageBytes, &index); err != nil {
		return ArcGISResult{}, err
	}
	if index.IDs == nil || index.ExceededTransferLimit || len(index.IDs) != *count.Count || index.ObjectIDField == "" {
		return ArcGISResult{}, &Failure{Kind: Incomplete, Detail: "arcgis_index_mismatch"}
	}
	if *count.Count == 0 {
		// A matching empty ID list confirms no coverage. No artifact is needed.
		return ArcGISResult{}, nil
	}
	slices.Sort(index.IDs)
	if len(slices.Compact(index.IDs)) != len(index.IDs) {
		return ArcGISResult{}, &Failure{Kind: Incomplete, Detail: "arcgis_index_mismatch"}
	}
	fields := strings.Split(base.Get("outFields"), ",")
	if len(fields) == 1 && strings.TrimSpace(fields[0]) == "" {
		base.Set("outFields", "*")
	} else if !slices.Contains(fields, "*") &&
		!slices.ContainsFunc(fields, func(field string) bool { return strings.EqualFold(strings.TrimSpace(field), index.ObjectIDField) }) {
		base.Set("outFields", strings.Join(append(fields, index.ObjectIDField), ","))
	}
	base.Set("returnGeometry", "true")

	download, cancel := context.WithCancel(ctx)
	defer cancel()
	reader, writer := io.Pipe()
	written := make(chan struct{})
	go func() {
		err := h.writeArcGIS(download, endpoint, base, index, policy, writer)
		_ = writer.CloseWithError(err)
		close(written)
	}()
	file, persistErr := store.Persist(download, h.download(reader, -1))
	_ = reader.Close()
	cancel()
	<-written
	if persistErr != nil {
		var failure *Failure
		if errors.As(persistErr, &failure) {
			return ArcGISResult{}, failure
		}
		return ArcGISResult{}, classify(ctx, persistErr)
	}
	return ArcGISResult{Artifact: file, Features: len(index.IDs)}, nil
}

func (h *HTTP) writeArcGIS(ctx context.Context, endpoint *url.URL, query url.Values, index arcGISIDs, policy ArcGISPolicy, writer io.Writer) error {
	var initial []byte
	for start := 0; start < len(index.IDs); {
		batch := index.IDs[start:min(start+policy.PageSize, len(index.IDs))]
		page, size, err := h.arcGISFeaturePage(ctx, endpoint, query, batch, policy.MaxPageBytes)
		if err != nil {
			return err
		}
		// Reuse the smaller size for the rest of this selection.
		policy.PageSize = size
		batch = batch[:size]
		if err := verifyArcGISPage(page, index.ObjectIDField, batch); err != nil {
			return err
		}
		schema, err := json.Marshal(page.arcGISSchema)
		if err != nil {
			return &Failure{Kind: InvalidResponse}
		}
		if start == 0 {
			initial = schema
			if _, err := writer.Write(schema[:len(schema)-1]); err != nil {
				return err
			}
			if _, err := io.WriteString(writer, `,"features":[`); err != nil {
				return err
			}
		} else if !bytes.Equal(initial, schema) {
			return &Failure{Kind: InvalidResponse}
		}
		for i, feature := range page.Features {
			if start != 0 || i != 0 {
				if _, err := io.WriteString(writer, ","); err != nil {
					return err
				}
			}
			if _, err := writer.Write(feature); err != nil {
				return err
			}
		}
		start += size
	}
	_, err := io.WriteString(writer, "]}")
	return err
}

// Retry only oversized feature pages. Keep the unconsumed IDs in the
// caller's sorted index and never relax the byte limit for a single feature.
func (h *HTTP) arcGISFeaturePage(ctx context.Context, endpoint *url.URL, query url.Values, batch []int64, limit int64) (arcGISPage, int, error) {
	wanted := make([]string, len(batch))
	for i, id := range batch {
		wanted[i] = strconv.FormatInt(id, 10)
	}
	for {
		query.Set("objectIds", strings.Join(wanted, ","))
		var page arcGISPage
		err := h.arcGISRequest(ctx, endpoint, query, limit, &page)
		var failure *Failure
		if len(wanted) == 1 || !errors.As(err, &failure) || failure.Detail != "arcgis_page_limit" {
			return page, len(wanted), err
		}
		wanted = wanted[:len(wanted)/2]
	}
}

func verifyArcGISPage(page arcGISPage, idField string, batch []int64) error {
	// Do not emit quantized coordinates without their decoding transform.
	if len(page.Transform) != 0 && !bytes.Equal(page.Transform, []byte("null")) {
		return &Failure{Kind: InvalidResponse}
	}
	if page.ExceededTransferLimit || len(page.Features) != len(batch) {
		return &Failure{Kind: Incomplete, Detail: "arcgis_batch_mismatch"}
	}
	if page.GeometryType == "" || len(page.Fields) == 0 || len(page.SpatialReference) == 0 {
		return &Failure{Kind: InvalidResponse}
	}
	ids := make(map[int64]bool, len(batch))
	for _, feature := range page.Features {
		var raw struct {
			Attributes map[string]json.RawMessage `json:"attributes"`
		}
		if err := json.Unmarshal(feature, &raw); err != nil {
			return &Failure{Kind: InvalidResponse}
		}
		id, ok := raw.Attributes[idField]
		if !ok {
			for key, value := range raw.Attributes {
				if strings.EqualFold(key, idField) {
					id, ok = value, true
					break
				}
			}
		}
		value, err := strconv.ParseInt(string(id), 10, 64)
		if !ok || err != nil || ids[value] {
			return &Failure{Kind: Incomplete, Detail: "arcgis_batch_mismatch"}
		}
		ids[value] = true
	}
	for _, id := range batch {
		if !ids[id] {
			return &Failure{Kind: Incomplete, Detail: "arcgis_batch_mismatch"}
		}
	}
	return nil
}

func cloneQuery(input url.Values) url.Values {
	output := make(url.Values, len(input))
	for key, values := range input {
		output[key] = slices.Clone(values)
	}
	return output
}

func (h *HTTP) arcGISRequest(ctx context.Context, endpoint *url.URL, query url.Values, maxBytes int64, target any) error {
	_, _, err := retry(ctx, h.policy, func() (struct{}, *Failure) {
		return struct{}{}, h.arcGISRequestOnce(ctx, endpoint, query, maxBytes, target)
	})
	return err
}

func (h *HTTP) arcGISRequestOnce(ctx context.Context, endpoint *url.URL, query url.Values, maxBytes int64, target any) (failure *Failure) {
	var cooldown time.Duration
	ctx = context.WithValue(ctx, providerDelayKey{}, &cooldown)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.Scheme+"://"+endpoint.Host+endpoint.EscapedPath(), strings.NewReader(query.Encode()))
	if err != nil {
		return &Failure{Kind: InvalidRequest}
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept-Encoding", "gzip")
	response, err := h.client.Do(request)
	if err != nil {
		return classify(ctx, err)
	}
	defer closeResponse(response.Body, &failure)
	if response.StatusCode != http.StatusOK {
		return classifyStatus(response.StatusCode, response.Header.Get("Retry-After"))
	}
	raw, failure := readArcGISPage(ctx, response, maxBytes)
	if failure != nil {
		return failure
	}
	var provider struct {
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &provider); err != nil {
		return &Failure{Kind: InvalidResponse}
	}
	if provider.Error != nil {
		failure := classifyStatus(provider.Error.Code, response.Header.Get("Retry-After"))
		failure.ProviderCode = provider.Error.Code
		cooldown = failure.RetryAfter
		failure.Status = response.StatusCode
		return failure
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return &Failure{Kind: InvalidResponse}
	}
	return nil
}

// Limit both the wire payload and the decoded JSON, including gzip streams
// with large headers or concatenated members.
func readArcGISPage(ctx context.Context, response *http.Response, maxBytes int64) (raw []byte, failure *Failure) {
	encoded := &io.LimitedReader{R: response.Body, N: maxBytes + 1}
	var body io.Reader = encoded
	var err error
	switch strings.ToLower(strings.TrimSpace(response.Header.Get("Content-Encoding"))) {
	case "", "identity":
	case "gzip":
		var reader *gzip.Reader
		reader, err = gzip.NewReader(encoded)
		if err == nil {
			defer closeResponse(reader, &failure)
			body = reader
		}
	default:
		return nil, &Failure{Kind: InvalidResponse}
	}
	if err == nil {
		raw, err = io.ReadAll(io.LimitReader(body, maxBytes+1))
	}
	if encoded.N == 0 || int64(len(raw)) > maxBytes {
		return nil, &Failure{Kind: Incomplete, Detail: "arcgis_page_limit"}
	}
	if err != nil {
		var corrupt flate.CorruptInputError
		if errors.Is(err, gzip.ErrChecksum) || errors.Is(err, gzip.ErrHeader) || errors.As(err, &corrupt) {
			return nil, &Failure{Kind: InvalidResponse}
		}
		return nil, classify(ctx, err)
	}
	return raw, nil
}
