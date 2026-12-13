package acquisition

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
)

func TestHTTPRetryAndInterruptedTransfer(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch requests.Add(1) {
		case 1:
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.Header().Set("Content-Length", "20")
			_, _ = fmt.Fprint(w, "partial")
		default:
			_, _ = fmt.Fprint(w, "complete")
		}
	}))
	defer server.Close()

	root, err := artifact.New(t.TempDir(), 20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	client := &HTTP{
		client: server.Client(), policy: Policy{Attempts: 3, InitialBackoff: time.Millisecond, MaxBackoff: time.Millisecond, MaxRetryAfter: time.Second},
		validate: func(string) error { return nil },
	}
	result, err := client.Acquire(context.Background(), server.URL, root)
	if err != nil || result.Artifact.Size != 8 || requests.Load() != 3 {
		t.Fatalf("unexpected acquisition: %v, %v, requests=%d", result, err, requests.Load())
	}
}

func TestHTTPStatusHidesResponseAndSignedURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "10000")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = fmt.Fprint(w, "private provider diagnostic")
	}))
	defer server.Close()
	client := &HTTP{
		client: server.Client(), policy: Policy{Attempts: 3, MaxRetryAfter: time.Second},
		validate: func(string) error { return nil },
	}
	_, err := client.Acquire(context.Background(), server.URL+"?signature=sensitive", nil)
	var failure *Failure
	if !errors.As(err, &failure) || failure.Kind != RateLimited ||
		failure.Status != 429 || failure.RetryAfter != 10000*time.Second ||
		err.Error() != "http_rate_limited (HTTP 429)" {
		t.Fatalf("unexpected diagnostic: %v", err)
	}
}

func TestHTTPSAndRedirectAllowlist(t *testing.T) {
	client, err := NewHTTP([]string{"data.example.org"}, Policy{
		Attempts: 1, RequestTimeout: time.Second, InitialBackoff: time.Millisecond, MaxBackoff: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	for _, url := range []string{
		"http://data.example.org", "https://127.0.0.1", "https://data.example.org:1234",
		"https://someone@data.example.org", "https://data.example.org.evil.example",
	} {
		if err := client.validate(url); err == nil {
			t.Errorf("accepted disallowed endpoint %s", url)
		}
	}
	if err := client.validate("https://DATA.EXAMPLE.ORG:443/files"); err != nil {
		t.Fatal(err)
	}
	redirect, err := http.NewRequest(http.MethodGet, "https://another.example.org/data", nil)
	if err != nil {
		t.Fatal(err)
	}
	redirect.Header.Set("Referer", "https://data.example.org/signed?secret=value")
	if err := client.client.CheckRedirect(redirect, nil); err == nil {
		t.Fatal("accepted redirect outside allowlist")
	}
	if redirect.Header.Get("Referer") != "" {
		t.Fatal("redirect retained a signed source URL")
	}
}

func TestDialPinsOnlyValidatedPublicDNSAnswers(t *testing.T) {
	ctx := context.Background()
	valid := netip.MustParseAddr("93.184.215.14")
	for _, address := range []string{"127.0.0.1", "169.254.169.254", "100.64.0.1", "::ffff:10.0.0.1", "fd00::1"} {
		dialed := false
		dial := guardDial(
			func(context.Context, string, string) ([]netip.Addr, error) {
				return []netip.Addr{valid, netip.MustParseAddr(address)}, nil
			},
			func(context.Context, string, string) (net.Conn, error) {
				dialed = true
				return nil, errors.New("unexpected dial")
			},
		)
		_, err := dial(ctx, "tcp", "data.example.org:443")
		var failure *Failure
		if !errors.As(err, &failure) || failure.Kind != ForbiddenDestination || dialed {
			t.Fatalf("unsafe resolution %s was not rejected: %v", address, err)
		}
	}
	var pin string
	dial := guardDial(func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{valid}, nil
	}, func(_ context.Context, _, address string) (net.Conn, error) {
		pin = address
		return nil, errors.New("fixture")
	})
	_, _ = dial(ctx, "tcp", "data.example.org:443")
	if pin != "93.184.215.14:443" {
		t.Fatalf("dial resolved the name again: %s", pin)
	}
}
