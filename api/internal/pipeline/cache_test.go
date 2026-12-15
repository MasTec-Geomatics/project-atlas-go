package pipeline

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/pipeline/pipelinedb"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
)

func TestResourceIdentity(t *testing.T) {
	item := source{provider: 3, hosts: []string{"files.example.org"}, config: registry.Config{Retrieval: registry.Retrieval{Adapter: registry.DirectHTTP, Endpoint: "https://files.example.org/a?f=b"}}}
	other := item
	other.id = 2
	other.revision = 3
	other.config.Endpoint = "https://FILES.example.org:443/a?f=b"
	other.config.Layer = "second"
	if item.resourceKey() != other.resourceKey() {
		t.Fatal("one canonical file split across layers")
	}
	for _, change := range []func(*source){
		func(s *source) { s.provider++ }, func(s *source) { s.config.Endpoint += "1" }, func(s *source) { s.hosts = []string{"other.example.org"} },
	} {
		other = item
		change(&other)
		if item.resourceKey() == other.resourceKey() {
			t.Fatal("ineligible cache collision")
		}
	}
	item.config.Adapter = registry.GoAnywhere
	item.config.ArchiveMember = "well001.zip"
	other = item
	other.config.ArchiveMember = "well002.zip"
	if item.resourceKey() == other.resourceKey() {
		t.Fatal("two distinct share archives collided")
	}
}

func TestRejectFalseZIPAndHTML(t *testing.T) {
	for _, tc := range []struct {
		path, data string
		valid      bool
	}{
		{"layer.zip?f=b", "{}", false},
		{"data", " <!DOCTYPE html><html>", false},
		{"file", " <html>access denied", false},
		{"layer.geojson", "{}", true},
	} {
		f, err := os.CreateTemp(t.TempDir(), "input")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(tc.data); err != nil {
			t.Fatal(err)
		}
		err = validateEnvelope(f, "https://files.example.org/"+tc.path)
		_ = f.Close()
		if (err == nil) != tc.valid {
			t.Fatalf("%s: %v", tc.path, err)
		}
	}
}

func verifyCache(t *testing.T, p *Pipeline, run execution.Run, a artifact.Artifact) {
	t.Helper()
	ctx := t.Context()
	t.Run("overlapping transfers", func(t *testing.T) { verifyConcurrentResource(t, p, run) })
	item := source{provider: 1, revision: 1, hosts: []string{"unreachable.invalid"}, config: registry.Config{Retrieval: registry.Retrieval{Adapter: registry.DirectHTTP, Endpoint: "https://unreachable.invalid/draft"}}}
	q := pipelinedb.New(p.pool)
	initial := acquired{Artifact: a, etag: `"draft"`, modified: time.Unix(1700000000, 0), fresh: true}
	if err := p.saveDraft(ctx, item, run.State, initial); err != nil {
		t.Fatal(err)
	}
	probes := 0
	check := func(ctx context.Context, endpoint, tag string) (acquisition.HTTPVersion, error) {
		probes++
		if tag != initial.etag || endpoint != item.config.Endpoint {
			t.Fatal("wrong validator")
		}
		return acquisition.HTTPVersion{ETag: tag, Change: "unchanged"}, nil
	}
	loaded, ok, err := p.reuseResource(ctx, q, run, item, check)
	if err != nil || !ok || loaded.Artifact != a || !loaded.modified.Equal(initial.modified) || probes != 1 {
		t.Fatalf("draft transfer not reused: %+v %v", loaded, err)
	}
	other := run
	other.State = "NY"
	if _, ok, err := p.reuseResource(ctx, q, other, item, check); ok || err != nil || probes != 1 {
		t.Fatal("different state eligible")
	}
	changed := func(context.Context, string, string) (acquisition.HTTPVersion, error) {
		return acquisition.HTTPVersion{Change: "changed"}, nil
	}
	if _, ok, err := p.reuseResource(ctx, q, run, item, changed); ok || err != nil {
		t.Fatal("changed validator eligible")
	}
	// A concurrent load may share an unversioned transfer. An unrelated later
	// execution and an inspection cannot use it as a standing cache.
	item.config.Adapter = registry.GoAnywhere
	item.config.ArchiveMember = "file.zip"
	first := acquired{Artifact: a, fresh: true}
	if err := saveResource(ctx, q, item, "", first); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := p.reuseResource(ctx, q, other, item, check); err != nil || !ok {
		t.Fatalf("shared file missed: %v", err)
	}
	if _, ok, err := p.reuseResource(ctx, q, execution.Run{}, item, check); err != nil || ok {
		t.Fatal("unrelated load reused an unversioned file")
	}
	if err := p.invalidate(ctx, run, item, first); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := p.reuseResource(ctx, q, run, item, check); err != nil || ok {
		t.Fatal("invalid resource retained")
	}
	file, err := p.store.OpenVerified(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if err := p.saveCheckpoint(ctx, run, item, first); err != nil {
		t.Fatal(err)
	}
	pinned, err := q.RecoveryArtifacts(ctx)
	if err != nil || len(pinned) != 1 {
		t.Fatal("recovery artifact not protected", err)
	}
	if err := p.invalidate(ctx, run, item, first); err != nil {
		t.Fatal(err)
	}
	pinned, err = q.RecoveryArtifacts(ctx)
	if err != nil || len(pinned) != 0 {
		t.Fatal("invalid checkpoint retained", err)
	}
}

// Drive the shared-volume lease and SQL index from competing consumers.
// Only the fixture server receives HTTP traffic.
func verifyConcurrentResource(t *testing.T, p *Pipeline, run execution.Run) {
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	var transfers atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		transfers.Add(1)
		_, _ = w.Write([]byte("same resource"))
	}))
	defer server.Close()
	q := pipelinedb.New(p.pool)
	item := source{provider: 1, revision: 1, hosts: []string{"unreachable.invalid"}, config: registry.Config{Retrieval: registry.Retrieval{Adapter: registry.DirectHTTP, Endpoint: "https://unreachable.invalid/overlap"}}}
	owner, err := p.leaseResource(ctx, item)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.close()
	permit := p.ProviderPermit(item.provider, 0)
	finish, err := permit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = finish(0) }()
	expired, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	if release, err := p.leaseResource(expired, item); !errors.Is(err, context.DeadlineExceeded) {
		if release != nil {
			release.close()
		}
		t.Fatalf("waiter: %v", err)
	}
	// The owner loses the response mid-transfer. Hand off the provider
	// cooldown before releasing its resource lease without a cache entry.
	partial := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(io.ErrUnexpectedEOF))
	if _, err := p.store.Persist(ctx, partial); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected interrupted owner transfer: %v", err)
	}
	const cooldown = 250 * time.Millisecond
	notBefore := time.Now().Add(cooldown)
	if err := finish(cooldown); err != nil {
		t.Fatal(err)
	}
	get := func(item source) (artifact.Artifact, error) {
		release, err := p.leaseResource(ctx, item)
		if err != nil {
			return artifact.Artifact{}, err
		}
		defer release.close()
		result, hit, err := p.reuseResource(ctx, q, run, item, nil)
		if err != nil || hit {
			return result.Artifact, err
		}
		done, err := permit(ctx)
		if err != nil {
			return artifact.Artifact{}, err
		}
		defer func() {
			if err := done(0); err != nil {
				t.Errorf("release replacement permit: %v", err)
			}
		}()
		if time.Now().Before(notBefore) {
			return artifact.Artifact{}, errors.New("replacement bypassed provider cooldown")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
		if err != nil {
			return artifact.Artifact{}, err
		}
		response, err := server.Client().Do(req)
		if err != nil {
			return artifact.Artifact{}, err
		}
		defer func() { _ = response.Body.Close() }()
		a, err := p.store.Persist(ctx, response.Body)
		if err != nil {
			return artifact.Artifact{}, err
		}
		value := acquired{Artifact: a, fresh: true}
		if err := registerArtifact(ctx, q, value); err != nil {
			return artifact.Artifact{}, err
		}
		return a, saveResource(ctx, q, item, "", value)
	}
	results := make(chan artifact.Artifact, 2)
	for _, layer := range []string{"roads", "rivers"} {
		other := item
		other.config.Layer = layer
		go func() {
			a, err := get(other)
			if err != nil {
				t.Errorf("resource transfer: %v", err)
			}
			results <- a
		}()
	}
	owner.releaseTransfer()
	if first, second := <-results, <-results; first != second || first.Size == 0 || transfers.Load() != 1 {
		t.Fatalf("transfers %d: %v / %v", transfers.Load(), first, second)
	}
}
