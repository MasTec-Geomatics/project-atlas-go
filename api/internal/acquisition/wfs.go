package acquisition

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
)

const EmptyCoverage FailureKind = "empty_coverage"

type WFSRequest struct {
	Version       string
	Layer         string
	BoundingBox   [4]float64
	MaxFeatures   int
	ShorthandBBox bool
}

func (h *HTTP) AcquireWFS(ctx context.Context, endpoint string, params WFSRequest, store *artifact.Store) (artifact.Artifact, error) {
	if err := h.validate(endpoint); err != nil {
		return artifact.Artifact{}, err
	}
	u, err := url.Parse(endpoint)
	if err != nil || store == nil || params.Layer == "" || params.MaxFeatures < 1 {
		return artifact.Artifact{}, &Failure{Kind: InvalidRequest}
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return artifact.Artifact{}, &Failure{Kind: InvalidRequest}
	}
	query.Set("service", "WFS")
	query.Set("request", "GetFeature")
	query.Set("version", params.Version)
	switch params.Version {
	case "1.1.0":
		query.Set("typeName", params.Layer)
		query.Del("typeNames")
	case "2.0.0":
		query.Set("typeNames", params.Layer)
		query.Del("typeName")
	default:
		return artifact.Artifact{}, &Failure{Kind: InvalidRequest}
	}
	bounds, err := wfsBounds(params.BoundingBox, params.ShorthandBBox)
	if err != nil {
		return artifact.Artifact{}, err
	}
	query.Set("bbox", bounds)
	query.Del("count")
	query.Del("maxFeatures")
	query.Del("startIndex")
	query.Del("outputFormat")

	query.Set("resultType", "hits")
	u.RawQuery = query.Encode()
	count, _, err := retry(ctx, h.policy, func() (int, *Failure) {
		response, failure := h.wfsResponse(ctx, u.String())
		if failure != nil {
			return 0, failure
		}
		defer func() { _ = response.Body.Close() }()
		return wfsHits(io.LimitReader(response.Body, 1<<20), params.MaxFeatures)
	})
	if err != nil {
		return artifact.Artifact{}, err
	}
	query.Del("resultType")
	u.RawQuery = query.Encode()
	result, _, err := retry(ctx, h.policy, func() (artifact.Artifact, *Failure) {
		return h.wfsFeatures(ctx, u.String(), count, store)
	})
	return result, err
}

func wfsBounds(bounds [4]float64, shorthand bool) (string, error) {
	if bounds[0] < -180 || bounds[2] > 180 || bounds[1] < -90 || bounds[3] > 90 ||
		bounds[0] >= bounds[2] || bounds[1] >= bounds[3] {
		return "", &Failure{Kind: InvalidRequest}
	}
	values := make([]string, 4, 5)
	for i, value := range bounds {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return "", &Failure{Kind: InvalidRequest}
		}
		values[i] = strconv.FormatFloat(value, 'f', -1, 64)
	}
	if !shorthand {
		values = append(values, "urn:ogc:def:crs:OGC:1.3:CRS84")
	}
	return strings.Join(values, ","), nil
}

func wfsHits(input io.Reader, maxFeatures int) (int, *Failure) {
	decoder := xml.NewDecoder(input)
	for {
		token, err := decoder.Token()
		if err != nil {
			return 0, &Failure{Kind: InvalidResponse}
		}
		root, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		if !wfsCollection(root) {
			return 0, &Failure{Kind: InvalidResponse}
		}
		for _, attr := range root.Attr {
			if attr.Name.Local == "numberMatched" || attr.Name.Local == "numberOfFeatures" {
				count, err := strconv.Atoi(attr.Value)
				if err == nil && count == 0 {
					return 0, &Failure{Kind: EmptyCoverage}
				}
				if err == nil && count > 0 && count <= maxFeatures {
					return count, nil
				}
				return 0, &Failure{Kind: Incomplete}
			}
		}
		return 0, &Failure{Kind: InvalidResponse}
	}
}

func wfsCollection(root xml.StartElement) bool {
	return root.Name.Local == "FeatureCollection" &&
		(root.Name.Space == "http://www.opengis.net/wfs" || root.Name.Space == "http://www.opengis.net/wfs/2.0")
}

func (h *HTTP) wfsResponse(ctx context.Context, endpoint string) (*http.Response, *Failure) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, &Failure{Kind: InvalidRequest}
	}
	response, err := h.client.Do(request)
	if err != nil {
		return nil, classify(ctx, err)
	}
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		return nil, classifyStatus(response.StatusCode, response.Header.Get("Retry-After"))
	}
	return response, nil
}

func (h *HTTP) wfsFeatures(ctx context.Context, endpoint string, count int, store *artifact.Store) (artifact.Artifact, *Failure) {
	requestCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	response, failure := h.wfsResponse(requestCtx, endpoint)
	if failure != nil {
		return artifact.Artifact{}, failure
	}
	defer func() { _ = response.Body.Close() }()
	reader, writer := io.Pipe()
	done := make(chan struct{})
	go func() {
		err := verifyFeatureCollection(io.TeeReader(response.Body, writer), count)
		_ = writer.CloseWithError(err)
		close(done)
	}()
	result, err := store.Persist(requestCtx, reader)
	_ = reader.Close()
	cancel()
	<-done
	if err != nil {
		return artifact.Artifact{}, classify(ctx, err)
	}
	return result, nil
}

func verifyFeatureCollection(input io.Reader, expected int) error {
	decoder := xml.NewDecoder(input)
	depth, features, memberDepth := 0, 0, 0
	seen := make(map[string]bool)
	rootClosed := false
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) && rootClosed {
			break
		}
		if err != nil {
			return &Failure{Kind: InvalidResponse, Retryable: true}
		}
		switch item := token.(type) {
		case xml.StartElement:
			depth++
			if depth > 128 || rootClosed {
				return &Failure{Kind: InvalidResponse}
			}
			if depth == 1 && !wfsCollection(item) {
				return &Failure{Kind: InvalidResponse}
			}
			if depth == 2 && (item.Name.Local == "member" || item.Name.Local == "featureMember" || item.Name.Local == "featureMembers") {
				memberDepth = depth + 1
			}
			if memberDepth != 0 && depth == memberDepth {
				features++
				var id string
				for _, attr := range item.Attr {
					if attr.Name.Local == "id" && strings.HasPrefix(attr.Name.Space, "http://www.opengis.net/gml") {
						id = attr.Value
						break
					}
					if attr.Name.Local == "fid" && attr.Name.Space == "" {
						id = attr.Value
					}
				}
				if id == "" || seen[id] || features > expected {
					return &Failure{Kind: Incomplete}
				}
				seen[id] = true
			}
		case xml.EndElement:
			if depth == 2 {
				memberDepth = 0
			}
			depth--
			if depth == 0 {
				rootClosed = true
			}
		case xml.Directive:
			return &Failure{Kind: InvalidResponse}
		}
	}
	if features != expected {
		return &Failure{Kind: Incomplete}
	}
	return nil
}
