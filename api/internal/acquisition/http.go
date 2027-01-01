package acquisition

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
)

type FailureKind string

const (
	UnsupportedProbe     FailureKind = "unsupported_probe"
	ForbiddenDestination FailureKind = "forbidden_destination"
	DNS                  FailureKind = "dns_failure"
	ConnectionTimeout    FailureKind = "connection_timeout"
	ConnectionRefused    FailureKind = "connection_refused"
	ConnectionReset      FailureKind = "connection_reset"
	TLS                  FailureKind = "tls_failure"
	ResponseTimeout      FailureKind = "response_timeout"
	RateLimited          FailureKind = "http_rate_limited"
	Authentication       FailureKind = "provider_authentication_failure"
	Authorization        FailureKind = "provider_authorization_failure"
	ProviderFailure      FailureKind = "provider_server_failure"
	InvalidRequest       FailureKind = "invalid_request"
	InvalidResponse      FailureKind = "invalid_response"
	Incomplete           FailureKind = "incomplete_acquisition"
	ArtifactTooLarge     FailureKind = "artifact_too_large"
	StorageFull          FailureKind = "storage_full"
	ArtifactFailure      FailureKind = "artifact_failure"
	Canceled             FailureKind = "cancellation"
	Deadline             FailureKind = "deadline_expiration"
	ProviderBudget       FailureKind = "provider_budget_unavailable"
	NetworkUnreachable   FailureKind = "network_unreachable"
	NetworkFailure       FailureKind = "network_failure"
)

type Failure struct {
	Kind         FailureKind
	Detail       FailureKind // Optional, allowlisted reason for the operator.
	Status       int
	ProviderCode int
	Retryable    bool
	RetryAfter   time.Duration
}

func (f *Failure) Error() string {
	if f.Status != 0 {
		return fmt.Sprintf("%s (HTTP %d)", f.Kind, f.Status)
	}
	return string(f.Kind)
}

type Policy struct {
	Attempts       int
	RequestTimeout time.Duration
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
	MaxRetryAfter  time.Duration
}

type HTTP struct {
	// Progress receives cumulative artifact bytes for each transfer attempt.
	// The total is -1 for unknown lengths, including merged ArcGIS pages.
	// Set before use. Callers should throttle expensive work.
	Progress func(done, total int64)

	client   *http.Client
	policy   Policy
	validate func(string) error
}

type Result struct {
	Artifact     artifact.Artifact
	ETag         string
	LastModified string
	Attempts     int
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func NewHTTP(allowedHosts []string, policy Policy) (*HTTP, error) {
	if len(allowedHosts) == 0 || policy.Attempts < 1 || policy.Attempts > 20 || policy.RequestTimeout <= 0 ||
		policy.InitialBackoff <= 0 || policy.MaxBackoff < policy.InitialBackoff ||
		policy.MaxBackoff > time.Hour || policy.MaxRetryAfter < 0 || policy.MaxRetryAfter > 24*time.Hour {
		return nil, errors.New("invalid acquisition limits or empty provider allowlist")
	}
	hosts := make(map[string]struct{}, len(allowedHosts))
	for _, host := range allowedHosts {
		host = strings.ToLower(host)
		if _, err := netip.ParseAddr(host); err == nil || len(host) > 253 || !strings.Contains(host, ".") {
			return nil, errors.New("provider allowlist requires DNS hostnames")
		}
		for _, label := range strings.Split(host, ".") {
			if !dnsLabel.MatchString(label) {
				return nil, errors.New("provider allowlist contains an invalid hostname")
			}
		}
		hosts[host] = struct{}{}
	}
	validate := func(raw string) error {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" ||
			(u.Port() != "" && u.Port() != "443") {
			return &Failure{Kind: ForbiddenDestination}
		}
		if _, allowed := hosts[strings.ToLower(u.Hostname())]; !allowed {
			return &Failure{Kind: ForbiddenDestination}
		}
		return nil
	}
	dialer := &net.Dialer{Timeout: min(10*time.Second, policy.RequestTimeout)}
	transport := &http.Transport{
		DialContext:            guardDial(net.DefaultResolver.LookupNetIP, dialer.DialContext),
		ForceAttemptHTTP2:      true,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    min(10*time.Second, policy.RequestTimeout),
		ResponseHeaderTimeout:  policy.RequestTimeout,
		MaxResponseHeaderBytes: 64 << 10,
		MaxIdleConnsPerHost:    2,
		IdleConnTimeout:        30 * time.Second,
		DisableCompression:     true,
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   policy.RequestTimeout,
		CheckRedirect: func(request *http.Request, previous []*http.Request) error {
			request.Header.Del("Referer")
			if len(previous) >= 5 {
				return &Failure{Kind: InvalidResponse}
			}
			return validate(request.URL.String())
		},
	}
	return &HTTP{client: client, policy: policy, validate: validate}, nil
}

func (h *HTTP) Close() { h.client.CloseIdleConnections() }

func (h *HTTP) Acquire(ctx context.Context, rawURL string, store *artifact.Store) (Result, error) {
	if err := h.validate(rawURL); err != nil {
		return Result{}, err
	}
	result, attempts, err := retry(ctx, h.policy, func() (Result, *Failure) {
		return h.acquireOnce(ctx, rawURL, store)
	})
	result.Attempts = attempts
	return result, err
}

func retry[T any](ctx context.Context, policy Policy, attempt func() (T, *Failure)) (T, int, error) {
	delay := policy.InitialBackoff
	for number := 1; ; number++ {
		value, failure := attempt()
		if failure == nil {
			return value, number, nil
		}
		if !failure.Retryable || number >= policy.Attempts || failure.RetryAfter > policy.MaxRetryAfter {
			return value, number, failure
		}
		jittered := time.Duration(rand.Int64N(int64(delay))) + 1
		timer := time.NewTimer(max(jittered, failure.RetryAfter))
		select {
		case <-ctx.Done():
			timer.Stop()
			return value, number, classify(ctx, ctx.Err())
		case <-timer.C:
		}
		delay = min(delay*2, policy.MaxBackoff)
	}
}

func (h *HTTP) acquireOnce(ctx context.Context, rawURL string, store *artifact.Store) (result Result, failure *Failure) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return Result{}, &Failure{Kind: InvalidRequest}
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return Result{}, classify(ctx, err)
	}
	defer closeResponse(resp.Body, &failure)
	if resp.StatusCode != http.StatusOK {
		return Result{}, classifyStatus(resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if resp.ContentLength == 0 || resp.Header.Get("Content-Range") != "" {
		return Result{}, &Failure{Kind: Incomplete, Status: resp.StatusCode, Retryable: true}
	}
	if store == nil {
		return Result{}, &Failure{Kind: ArtifactFailure}
	}
	if resp.ContentLength > store.Limit() {
		return Result{}, &Failure{Kind: ArtifactTooLarge}
	}
	file, err := store.Persist(ctx, h.download(resp.Body, resp.ContentLength))
	if err != nil {
		return Result{}, classify(ctx, err)
	}
	result = Result{Artifact: file, ETag: resourceETag(resp)}
	if modified := resourceModified(resp); !modified.IsZero() {
		result.LastModified = modified.UTC().Format(http.TimeFormat)
	}
	return result, nil
}

func (h *HTTP) download(source io.Reader, total int64) io.Reader {
	if h.Progress != nil {
		h.Progress(0, total)
	}
	return &downloadReader{source: source, total: total, progress: h.Progress}
}

type downloadReader struct {
	source      io.Reader
	done, total int64
	progress    func(int64, int64)
}

func (r *downloadReader) Read(data []byte) (int, error) {
	count, err := r.source.Read(data)
	r.done += int64(count)
	if count > 0 && r.progress != nil {
		r.progress(r.done, r.total)
	}
	// Reject empty responses even when the server omitted Content-Length.
	if r.done == 0 && err == io.EOF {
		return 0, io.ErrUnexpectedEOF
	}
	return count, err
}

func classifyStatus(status int, header string) *Failure {
	failure := &Failure{Status: status}
	switch {
	case status == http.StatusPartialContent:
		failure.Kind = Incomplete
	case status == http.StatusUnauthorized:
		failure.Kind = Authentication
	case status == http.StatusForbidden:
		failure.Kind = Authorization
	case status == http.StatusTooManyRequests:
		failure.Kind, failure.Retryable = RateLimited, true
	case status == http.StatusRequestTimeout:
		failure.Kind, failure.Retryable = ResponseTimeout, true
	case status >= 500:
		failure.Kind, failure.Retryable = ProviderFailure, true
	case status >= 400:
		failure.Kind = InvalidRequest
	default:
		failure.Kind = InvalidResponse
	}
	if failure.Retryable {
		failure.RetryAfter = retryAfter(header, time.Now())
		// Without a provider delay, a queued batch would immediately send
		// the next state to the same throttled host. Share a bounded pause.
		if failure.Kind == RateLimited && strings.TrimSpace(header) == "" {
			failure.RetryAfter = time.Minute
		}
	}
	return failure
}

// MaxProviderCooldown bounds Retry-After and recovery after a lost response.
const MaxProviderCooldown = 48 * time.Hour

func retryAfter(value string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil && seconds >= 0 {
		return time.Duration(min(seconds, int64(MaxProviderCooldown/time.Second))) * time.Second
	}
	if deadline, err := http.ParseTime(value); err == nil && deadline.After(now) {
		return min(deadline.Sub(now), MaxProviderCooldown)
	}
	return 0
}

func classify(ctx context.Context, err error) *Failure {
	if ctx.Err() == context.Canceled {
		return &Failure{Kind: Canceled}
	}
	if ctx.Err() == context.DeadlineExceeded {
		return &Failure{Kind: Deadline}
	}
	var known *Failure
	var dns *net.DNSError
	var netErr net.Error
	var operation *net.OpError
	var certainty *tls.CertificateVerificationError
	var malformedTLS tls.RecordHeaderError
	var unknownCA x509.UnknownAuthorityError
	var signedName x509.HostnameError
	var alert tls.AlertError
	switch {
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return &Failure{Kind: StorageFull}
	case errors.Is(err, artifact.ErrTooLarge):
		return &Failure{Kind: ArtifactTooLarge}
	case errors.As(err, &known):
		return known
	case errors.As(err, &dns):
		return &Failure{Kind: DNS, Retryable: !dns.IsNotFound}
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		return &Failure{Kind: NetworkUnreachable}
	case errors.Is(err, syscall.ECONNREFUSED):
		return &Failure{Kind: ConnectionRefused, Retryable: true}
	case errors.Is(err, syscall.ECONNRESET):
		return &Failure{Kind: ConnectionReset, Retryable: true}
	case errors.As(err, &certainty), errors.As(err, &malformedTLS), errors.As(err, &unknownCA),
		errors.As(err, &signedName), errors.As(err, &alert):
		return &Failure{Kind: TLS}
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return &Failure{Kind: Incomplete, Retryable: true}
	case errors.As(err, &netErr) && netErr.Timeout():
		if errors.As(err, &operation) && operation.Op == "dial" {
			return &Failure{Kind: ConnectionTimeout, Retryable: true}
		}
		return &Failure{Kind: ResponseTimeout, Retryable: true}
	case errors.As(err, &netErr):
		return &Failure{Kind: NetworkFailure, Retryable: true}
	default:
		return &Failure{Kind: ArtifactFailure}
	}
}
