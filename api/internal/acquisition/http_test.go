package acquisition

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"sync/atomic"
	"syscall"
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
	var progress [][2]int64
	client.Progress = func(done, total int64) {
		progress = append(progress, [2]int64{done, total})
	}
	result, err := client.Acquire(context.Background(), server.URL, root)
	if err != nil || result.Artifact.Size != 8 || requests.Load() != 3 {
		t.Fatalf("unexpected acquisition: %v, %v, requests=%d", result, err, requests.Load())
	}
	if !slices.Contains(progress, [2]int64{7, 20}) || !slices.Contains(progress, [2]int64{0, 8}) ||
		progress[len(progress)-1] != [2]int64{8, 8} {
		t.Fatalf("download progress did not reset for the retry: %v", progress)
	}
}

func TestHTTPProgressStreamsWithoutContentLength(t *testing.T) {
	const size = 128 << 10
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Trailer", "X-End")
		_, _ = w.Write(make([]byte, size))
	}))
	defer server.Close()
	store, err := artifact.New(t.TempDir(), size)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	var last int64
	var intermediate bool
	client := &HTTP{client: server.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }}
	client.Progress = func(done, total int64) {
		if done < last || total != -1 {
			t.Errorf("unexpected progress %d of %d after %d", done, total, last)
		}
		last = done
		intermediate = intermediate || (done > 0 && done < size)
	}
	client = client.WithPermit(func(context.Context) (func(time.Duration) error, error) {
		return func(time.Duration) error { return nil }, nil
	})
	if _, err := client.Acquire(t.Context(), server.URL, store); err != nil {
		t.Fatal(err)
	}
	if !intermediate || last != size {
		t.Fatalf("expected intermediate and final progress, got intermediate=%t, last=%d", intermediate, last)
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

func TestRetryAfterConsistentCeiling(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	for _, delay := range []string{"604800", now.Add(7 * 24 * time.Hour).Format(http.TimeFormat)} {
		if got := retryAfter(delay, now); got != 48*time.Hour {
			t.Errorf("delay = %v", got)
		}
	}
}

func TestResourceScopedETagAndUnsupportedProbe(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			http.Redirect(w, r, "/release", http.StatusFound)
		case "/head":
			w.WriteHeader(http.StatusMethodNotAllowed)
		default:
			w.Header().Set("ETag", `"abc"`)
			_, _ = fmt.Fprint(w, "payload")
		}
	}))
	defer server.Close()
	h := &HTTP{client: server.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }}
	store, err := artifact.New(t.TempDir(), 32)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	for _, tc := range []struct{ path, tag, change string }{
		{"/latest", "", "unknown"}, {"/release", `"abc"`, "unchanged"},
	} {
		result, err := h.Acquire(t.Context(), server.URL+tc.path, store)
		if err != nil || result.ETag != tc.tag {
			t.Errorf("download %s: %+v %v", tc.path, result, err)
		}
		version, err := h.CheckVersion(t.Context(), server.URL+tc.path, `"abc"`)
		if err != nil || version.ETag != tc.tag || version.Change != tc.change {
			t.Errorf("version %s: %+v %v", tc.path, version, err)
		}
	}
	_, err = h.CheckVersion(t.Context(), server.URL+"/head", "")
	var failure *Failure
	if !errors.As(err, &failure) || failure.Kind != "unsupported_probe" {
		t.Errorf("unexpected HEAD classification: %v", err)
	}
}

func TestArtifactLimitHasSpecificFailure(t *testing.T) {
	failure := classify(t.Context(), fmt.Errorf("download: %w", artifact.ErrTooLarge))
	if failure.Kind != ArtifactTooLarge || failure.Retryable {
		t.Fatalf("unexpected size failure: %v", failure)
	}
}

func TestNationalArchiveLimitBeforeTransfer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "21912902433")
		w.WriteHeader(200)
	}))
	defer server.Close()
	store, err := artifact.New(t.TempDir(), 16<<30)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	client := &HTTP{client: server.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }, Progress: func(int64, int64) { t.Error("started oversized transfer") }}
	_, err = client.Acquire(t.Context(), server.URL, store)
	var failure *Failure
	if !errors.As(err, &failure) || failure.Kind != ArtifactTooLarge || failure.Retryable {
		t.Fatalf("expected size refusal, got %v", err)
	}
}

// Without a declared size, stop after the first byte beyond the budget.
func TestUnknownLengthArchiveLimit(t *testing.T) {
	const limit = 128 << 10
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Trailer", "X-End")
		_, _ = w.Write(make([]byte, 2*limit))
	}))
	defer server.Close()
	dir := t.TempDir()
	store, err := artifact.New(dir, limit)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	var received int64
	client := &HTTP{client: server.Client(), policy: Policy{Attempts: 3, InitialBackoff: time.Millisecond}, validate: func(string) error { return nil }}
	client.Progress = func(done, total int64) {
		if total != -1 {
			t.Fatalf("expected chunked transfer, got total %d", total)
		}
		received = done
	}
	result, err := client.Acquire(t.Context(), server.URL, store)
	var failure *Failure
	if !errors.As(err, &failure) || failure.Kind != ArtifactTooLarge || failure.Retryable || result.Attempts != 1 || received != limit+1 {
		t.Fatalf("received=%d attempts=%d failure=%v", received, result.Attempts, err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("oversized transfer left files: %v %v", files, err)
	}
}

func TestNetworkUnreachable(t *testing.T) {
	for _, cause := range []error{syscall.ENETUNREACH, syscall.EHOSTUNREACH} {
		f := classify(t.Context(), &net.OpError{Op: "dial", Net: "tcp", Err: cause})
		if f.Kind != NetworkUnreachable || f.Retryable {
			t.Fatalf("unexpected network failure %+v", f)
		}
	}
}
