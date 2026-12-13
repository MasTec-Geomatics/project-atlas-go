package acquisition

import (
	"context"
	"io"
	"net/http"
	"sync"
	"time"
)

// Permit holds a provider slot until the response body is closed. Cooldown is
// shared with other processes when the provider requests a delayed retry.
type Permit func(context.Context) (release func(time.Duration), err error)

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
		release(0)
		return nil, err
	}
	var cooldown time.Duration
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusServiceUnavailable {
		cooldown = retryAfter(response.Header.Get("Retry-After"), time.Now())
	}
	response.Body = &permittedBody{ReadCloser: response.Body, release: release, cooldown: cooldown}
	return response, nil
}

func (t permittedTransport) CloseIdleConnections() {
	if transport, ok := t.next.(interface{ CloseIdleConnections() }); ok {
		transport.CloseIdleConnections()
	}
}

type permittedBody struct {
	io.ReadCloser
	once     sync.Once
	release  func(time.Duration)
	cooldown time.Duration
}

func (b *permittedBody) Close() error {
	var err error
	b.once.Do(func() {
		err = b.ReadCloser.Close()
		b.release(b.cooldown)
	})
	return err
}
