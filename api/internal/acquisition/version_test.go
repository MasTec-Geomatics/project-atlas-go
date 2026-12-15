package acquisition

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
)

func TestHTTPVersionCheckUsesStrongValidator(t *testing.T) {
	for _, tc := range []struct {
		name, previous, tag, verdict string
		code                         int
	}{
		{"same", `"v1"`, `"v1"`, "unchanged", 200},
		{"different", `"v1"`, `"v2"`, "changed", 200},
		{"no baseline", "", `"v1"`, "unknown", 200},
		{"weak baseline", `W/"v1"`, `"v2"`, "unknown", 200},
		{"weak result", `"v1"`, `W/"v2"`, "unknown", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				fallback := strings.HasPrefix(tc.tag, "W/") && request.Method == http.MethodGet
				if request.Method != http.MethodHead && !fallback {
					t.Errorf("unexpected version probe using %s", request.Method)
				}
				if tc.tag != "" {
					w.Header().Set("ETag", tc.tag)
				}
				w.WriteHeader(tc.code)
			}))
			defer server.Close()
			client := &HTTP{client: server.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }}
			observation, err := client.CheckVersion(context.Background(), server.URL, tc.previous)
			if err != nil || observation.Change != tc.verdict {
				t.Fatalf("%s got %+v, %v", tc.name, observation, err)
			}
		})
	}
}

func TestHeaderFallbackProbe(t *testing.T) {
	const modified = "Fri, 23 Feb 2024 15:25:36 GMT"
	for _, status := range []int{200, 405, 501} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method == http.MethodHead {
					w.WriteHeader(status)
					return
				}
				w.Header().Set("Last-Modified", modified)
				w.Header().Set("Content-Length", "1000000000")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}))
			defer server.Close()
			client := &HTTP{client: server.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			version, err := client.CheckVersion(ctx, server.URL, `"old"`)
			date, _ := http.ParseTime(modified)
			if err != nil || calls.Load() != 2 || !version.LastModified.Equal(date) || version.Change != "unknown" || ctx.Err() != nil {
				t.Fatalf("unexpected header fallback %+v %v (%d calls)", version, err, calls.Load())
			}
		})
	}
}

func TestModifiedRedirectIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest" {
			http.Redirect(w, r, "/other", http.StatusFound)
			return
		}
		w.Header().Add("Last-Modified", "Fri, 23 Feb 2024 15:25:36 GMT")
		if r.URL.Path == "/duplicate" {
			w.Header().Add("Last-Modified", "Sat, 24 Feb 2024 15:25:36 GMT")
		}
		_, _ = w.Write([]byte("data"))
	}))
	defer server.Close()
	store, err := artifact.New(t.TempDir(), 32)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	client := &HTTP{client: server.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }}
	for _, path := range []string{"/latest", "/duplicate"} {
		version, err := client.CheckVersion(t.Context(), server.URL+path, "")
		if err != nil || !version.LastModified.IsZero() {
			t.Errorf("untrusted version %s: %+v %v", path, version, err)
		}
		result, err := client.Acquire(t.Context(), server.URL+path, store)
		if err != nil || result.LastModified != "" {
			t.Errorf("untrusted install %s: %+v %v", path, result, err)
		}
	}
}

func TestInstalledTimestampComparison(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		remote, installed string
		date              time.Time
		want              string
	}{
		{"", "", now, "unchanged"},
		{"", "", now.Add(time.Hour), "changed"},
		{"", "", time.Time{}, "unknown"},
		{`"same"`, `"same"`, now.Add(time.Hour), "unchanged"},
		{`"different"`, `"old"`, now, "changed"},
	} {
		v := HTTPVersion{ETag: tc.remote, LastModified: now}
		if got := v.Compare(tc.installed, tc.date); got != tc.want {
			t.Errorf("got %s, want %s", got, tc.want)
		}
	}
}

func TestUntrustedETagsCannotEnterVersionHistory(t *testing.T) {
	for _, values := range [][]string{{`"v1"`, `"v2"`}, {"\x22\xff\x22"}} {
		response := &http.Response{Request: &http.Request{}, Header: http.Header{"Etag": values}}
		if tag := resourceETag(response); tag != "" {
			t.Fatal("invalid ETag accepted")
		}
	}
}

func TestProbeUsesParsedHeadValidators(t *testing.T) {
	for _, tc := range []struct {
		name, tag, date, want string
		get                   bool
	}{
		{"invalid date", "", "invalid", "changed", true},
		{"weak tag", `W/"old"`, "", "changed", true},
		{"valid date", `W/"old"`, "Fri, 23 Feb 2024 15:25:36 GMT", "unknown", false},
		{"strong tag", `"old"`, "invalid", "unchanged", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotGET atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodHead {
					w.Header().Set("ETag", tc.tag)
					w.Header().Set("Last-Modified", tc.date)
					return
				}
				gotGET.Store(true)
				w.Header().Set("ETag", `"new"`)
			}))
			defer server.Close()
			client := &HTTP{client: server.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }}
			v, err := client.CheckVersion(t.Context(), server.URL, `"old"`)
			if err != nil || gotGET.Load() != tc.get || v.Change != tc.want {
				t.Fatalf("GET=%v version=%+v err=%v", gotGET.Load(), v, err)
			}
		})
	}
}
