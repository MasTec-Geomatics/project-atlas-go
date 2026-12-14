package acquisition

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"
)

// Permit holds a provider slot until the response body is closed. Cooldown is
// shared with other processes when the provider requests a delayed retry.
type Permit func(context.Context) (release func(time.Duration) error, err error)

func (h *HTTP) WithPermit(permit Permit) *HTTP {
	client := *h.client
	client.Transport = permittedTransport{next: client.Transport, permit: permit}
	return &HTTP{client: &client, policy: h.policy, validate: h.validate}
}

type permittedTransport struct {
	next   http.RoundTripper
	permit Permit
}

func (t permittedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	release, err := t.permit(request.Context())
	if err != nil {
		return nil, err
	}
	response, err := t.next.RoundTrip(request)
	if err != nil {
		return nil, errors.Join(release(0), err)
	}
	cooldown := classifyStatus(response.StatusCode, response.Header.Get("Retry-After")).RetryAfter
	// ArcGIS may encode a provider failure in a successful HTTP response.
	// Client timeouts wrap the body, so carry its cooldown via the request.
	extra, _ := request.Context().Value(providerDelayKey{}).(*time.Duration)
	response.Body = &permittedBody{ReadCloser: response.Body, release: func() error {
		if extra != nil {
			cooldown = max(cooldown, *extra)
		}
		return release(cooldown)
	}}
	return response, nil
}

func (t permittedTransport) CloseIdleConnections() {
	if transport, ok := t.next.(interface{ CloseIdleConnections() }); ok {
		transport.CloseIdleConnections()
	}
}

type providerDelayKey struct{}

type permittedBody struct {
	io.ReadCloser
	once    sync.Once
	release func() error
}

func (b *permittedBody) Close() error {
	var err error
	b.once.Do(func() {
		err = errors.Join(b.ReadCloser.Close(), b.release())
	})
	return err
}

func closeResponse(body io.Closer, failure **Failure) {
	err := body.Close()
	if err == nil {
		return
	}
	var provider *Failure
	if errors.As(err, &provider) {
		// A failed shared write must not shorten this caller's backoff.
		result := *provider
		if prior := *failure; prior != nil {
			result.RetryAfter = max(result.RetryAfter, prior.RetryAfter)
		}
		*failure = &result
	} else if *failure == nil {
		*failure = &Failure{Kind: NetworkFailure, Retryable: true}
	}
}
