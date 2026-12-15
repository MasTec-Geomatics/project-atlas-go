package acquisition

import (
	"context"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

type HTTPVersion struct {
	ETag         string
	LastModified time.Time
	Change       string
}

// CheckVersion permits artifact reuse only on a matching strong ETag.
// A timestamp alone can support monitoring, never cache validation.
func (h *HTTP) CheckVersion(ctx context.Context, rawURL, installedETag string) (HTTPVersion, error) {
	if err := h.validate(rawURL); err != nil {
		return HTTPVersion{}, err
	}
	method := http.MethodHead
	version, _, err := retry(ctx, h.policy, func() (HTTPVersion, *Failure) {
		remote, failure := h.probeHeaders(ctx, method, rawURL)
		if method == http.MethodHead && failure != nil && failure.Kind == UnsupportedProbe {
			method = http.MethodGet
			return h.probeHeaders(ctx, method, rawURL)
		}
		return remote, failure
	})
	version.Change = version.Compare(installedETag, time.Time{})
	return version, err
}

// Compare only validators of the same type for the same configured resource.
func (v HTTPVersion) Compare(etag string, modified time.Time) string {
	switch {
	case strongValidator(v.ETag) && strongValidator(etag):
		if v.ETag == etag {
			return "unchanged"
		}
	case !modified.IsZero() && !v.LastModified.IsZero():
		if v.LastModified.Equal(modified) {
			return "unchanged"
		}
	default:
		return "unknown"
	}
	return "changed"
}

// A streamed GET can expose validators omitted by HEAD. Close immediately
// after headers, before reading or retaining any of the response body.
func (h *HTTP) probeHeaders(ctx context.Context, method, rawURL string) (version HTTPVersion, failure *Failure) {
	request, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return HTTPVersion{}, &Failure{Kind: InvalidRequest}
	}
	response, err := h.client.Do(request)
	if err != nil {
		return HTTPVersion{}, classify(ctx, err)
	}
	defer closeResponse(response.Body, &failure)
	if response.StatusCode == http.StatusMethodNotAllowed || response.StatusCode == http.StatusNotImplemented {
		return HTTPVersion{}, &Failure{Kind: UnsupportedProbe, Status: response.StatusCode}
	}
	if response.StatusCode != http.StatusOK {
		return HTTPVersion{}, classifyStatus(response.StatusCode, response.Header.Get("Retry-After"))
	}
	if response.Header.Get("Content-Range") != "" {
		return HTTPVersion{}, &Failure{Kind: InvalidResponse}
	}
	if method == http.MethodHead && response.Header.Get("ETag") == "" && response.Header.Get("Last-Modified") == "" {
		return HTTPVersion{}, &Failure{Kind: UnsupportedProbe}
	}
	return HTTPVersion{ETag: resourceETag(response), LastModified: resourceModified(response)}, nil
}

func resourceModified(response *http.Response) time.Time {
	if response.Request == nil || response.Request.Response != nil || len(response.Header.Values("Last-Modified")) != 1 {
		return time.Time{}
	}
	modified, _ := http.ParseTime(response.Header.Get("Last-Modified"))
	return modified
}

func strongValidator(value string) bool {
	if len(value) < 2 || len(value) > 4096 || !utf8.ValidString(value) || value[0] != '"' || value[len(value)-1] != '"' {
		return false
	}
	return strings.IndexFunc(value[1:len(value)-1], func(char rune) bool {
		return char <= ' ' || char == 0x7f || char == '"'
	}) == -1
}

// An ETag identifies a version of a particular resource. The cache is
// keyed by the configured URL and cannot validate a redirect target.
func resourceETag(response *http.Response) string {
	if response.Request == nil || response.Request.Response != nil {
		return ""
	}
	tag := response.Header.Get("ETag")
	if len(response.Header.Values("ETag")) != 1 || !strongValidator(tag) {
		return ""
	}
	return tag
}
