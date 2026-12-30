package acquisition

import (
	"bytes"
	"context"
	"crypto/sha256"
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

const WFSPartitionLimit FailureKind = "wfs_partition_limit"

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
	for key := range query {
		switch strings.ToLower(key) {
		case "service", "request", "version", "typename", "typenames", "bbox", "count", "maxfeatures", "startindex", "outputformat", "resulttype":
			query.Del(key)
		}
	}
	query.Set("service", "WFS")
	query.Set("request", "GetFeature")
	query.Set("version", params.Version)
	switch params.Version {
	case "1.1.0":
		query.Set("typeName", params.Layer)
		// The shorthand MapServer profile omits numberOfFeatures for
		// default GML2 hits. Request GML3 for both hits and data.
		if params.ShorthandBBox {
			query.Set("outputFormat", "GML3")
		}
	case "2.0.0":
		query.Set("typeNames", params.Layer)
	default:
		return artifact.Artifact{}, &Failure{Kind: InvalidRequest}
	}
	bounds, err := wfsBounds(params.BoundingBox, params.ShorthandBBox)
	if err != nil {
		return artifact.Artifact{}, err
	}
	query.Set("bbox", bounds)

	query.Set("resultType", "hits")
	u.RawQuery = query.Encode()
	count, _, err := retry(ctx, h.policy, func() (n int, failure *Failure) {
		response, failure := h.wfsResponse(ctx, u.String())
		if failure != nil {
			return 0, failure
		}
		defer closeResponse(response.Body, &failure)
		return wfsHits(ctx, response.Body, params.MaxFeatures)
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

func wfsHits(ctx context.Context, input io.Reader, maxFeatures int) (int, *Failure) {
	const maxBytes = 1 << 20
	data, err := io.ReadAll(io.LimitReader(input, maxBytes+1))
	if err != nil {
		return 0, classify(ctx, err)
	}
	if len(data) > maxBytes {
		return 0, &Failure{Kind: InvalidResponse}
	}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	count := -1
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) && count >= 0 {
			break
		}
		if err != nil {
			return 0, &Failure{Kind: InvalidResponse}
		}
		switch item := token.(type) {
		case xml.StartElement:
			if count >= 0 || !wfsCollection(item) || decoder.Skip() != nil {
				return 0, &Failure{Kind: InvalidResponse}
			}
			for _, attr := range item.Attr {
				if attr.Name.Local != "numberMatched" && attr.Name.Local != "numberOfFeatures" {
					continue
				}
				if count >= 0 {
					return 0, &Failure{Kind: InvalidResponse}
				}
				count, err = strconv.Atoi(attr.Value)
				if err != nil || count < 0 || count > maxFeatures {
					return 0, &Failure{Kind: Incomplete}
				}
			}
			if count < 0 {
				return 0, &Failure{Kind: InvalidResponse, Detail: "wfs_missing_count"}
			}
		case xml.CharData:
			if len(bytes.TrimSpace(item)) != 0 {
				return 0, &Failure{Kind: InvalidResponse}
			}
		case xml.Directive:
			return 0, &Failure{Kind: InvalidResponse}
		}
	}
	if count == 0 {
		return 0, &Failure{Kind: EmptyCoverage}
	}
	return count, nil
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
		failure := classifyStatus(response.StatusCode, response.Header.Get("Retry-After"))
		closeResponse(response.Body, &failure)
		return nil, failure
	}
	return response, nil
}

func (h *HTTP) wfsFeatures(ctx context.Context, endpoint string, count int, store *artifact.Store) (result artifact.Artifact, failure *Failure) {
	requestCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	response, failure := h.wfsResponse(requestCtx, endpoint)
	if failure != nil {
		return artifact.Artifact{}, failure
	}
	defer closeResponse(response.Body, &failure)
	reader, writer := io.Pipe()
	done := make(chan struct{})
	go func() {
		err := verifyFeatureCollection(io.TeeReader(response.Body, writer), count)
		_ = writer.CloseWithError(err)
		close(done)
	}()
	result, err := store.Persist(requestCtx, h.download(reader, response.ContentLength))
	_ = reader.Close()
	cancel()
	<-done
	if err != nil {
		return artifact.Artifact{}, classify(ctx, err)
	}
	return result, nil
}

func verifyFeatureCollection(input io.Reader, expected int) error {
	// Limit reads before Token allocates a whole text node. Reset the budget
	// per token so ordinary multi-gigabyte collections can still stream.
	const tokenBudget = 8 << 20
	limited := &io.LimitedReader{R: input}
	decoder := xml.NewDecoder(limited)
	depth, features, memberDepth := 0, 0, 0
	// Never retain variable-length provider IDs for the lifetime of the collection.
	seen := make(map[[sha256.Size]byte]bool)
	rootClosed := false
	for {
		limited.N = tokenBudget
		token, err := decoder.Token()
		if limited.N == 0 {
			return &Failure{Kind: InvalidResponse}
		}
		if errors.Is(err, io.EOF) && rootClosed {
			break
		}
		if err != nil {
			var syntax *xml.SyntaxError
			if errors.As(err, &syntax) || errors.Is(err, io.EOF) {
				return &Failure{Kind: InvalidResponse, Retryable: true}
			}
			return err
		}
		switch item := token.(type) {
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(item)) != 0 {
				return &Failure{Kind: InvalidResponse}
			}
		case xml.StartElement:
			depth++
			if depth > 128 || rootClosed {
				return &Failure{Kind: InvalidResponse}
			}
			if depth == 1 && !wfsCollection(item) {
				return &Failure{Kind: InvalidResponse}
			}
			if item.Name.Space == "http://www.opengis.net/wfs/2.0" && item.Name.Local == "truncatedResponse" {
				return &Failure{Kind: Incomplete}
			}
			if depth == 1 {
				for _, attr := range item.Attr {
					if attr.Name.Space != "" {
						continue
					}
					if item.Name.Space == "http://www.opengis.net/wfs/2.0" && attr.Name.Local == "numberMatched" && attr.Value == "unknown" {
						continue
					}
					switch attr.Name.Local {
					case "numberMatched", "numberReturned", "numberOfFeatures":
						n, err := strconv.Atoi(attr.Value)
						if err != nil || n != expected {
							return &Failure{Kind: Incomplete}
						}
					}
				}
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
				key := sha256.Sum256([]byte(id))
				if id == "" || seen[key] || features > expected {
					return &Failure{Kind: Incomplete}
				}
				seen[key] = true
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
