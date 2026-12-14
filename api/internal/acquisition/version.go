package acquisition

import (
	"context"
	"net/http"
	"strings"
	"time"
)

type HTTPVersion struct {
	ETag         string
	LastModified time.Time
	Change       string
}

// CheckVersion uses a non-mutating HEAD request and a strong installed
// validator. Availability and comparability are independent outcomes.
func (h *HTTP) CheckVersion(ctx context.Context, rawURL, installedETag string) (HTTPVersion, error) {
	if err := h.validate(rawURL); err != nil {
		return HTTPVersion{}, err
	}
	version, _, err := retry(ctx, h.policy, func() (HTTPVersion, *Failure) {
		return h.checkVersionOnce(ctx, rawURL, installedETag)
	})
	return version, err
}

func (h *HTTP) checkVersionOnce(ctx context.Context, rawURL, installedETag string) (version HTTPVersion, failure *Failure) {
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return HTTPVersion{}, &Failure{Kind: InvalidRequest}
	}
	haveInstalled := strongValidator(installedETag)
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
	etag := resourceETag(response)
	modified, _ := http.ParseTime(response.Header.Get("Last-Modified"))
	difference := "unknown"
	if etag != "" && haveInstalled {
		difference = "changed"
		if etag == installedETag {
			difference = "unchanged"
		}
	}
	return HTTPVersion{ETag: etag, LastModified: modified, Change: difference}, nil
}

func strongValidator(value string) bool {
	if len(value) < 2 || len(value) > 4096 || value[0] != '"' || value[len(value)-1] != '"' {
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
	if !strongValidator(tag) {
		return ""
	}
	return tag
}
