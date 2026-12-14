package acquisition

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
)

func TestShareFollowsSessionAndExactFileSelection(t *testing.T) {
	var invalid atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /link/fixture", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "share_session", Value: "fixture", Path: "/"})
		_, _ = fmt.Fprint(w, `<html><form id="fileList" action="/files"><input name="javax.faces.ViewState" value="first"></form></html>`)
	})
	mux.HandleFunc("POST /files", func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("share_session")
		if err != nil || cookie.Value != "fixture" {
			t.Error("share session cookie was not retained")
		}
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if r.Header.Get("Faces-Request") == "partial/ajax" {
			if r.Form.Get(viewState) != "first" || r.Form.Get("fileTable_rows") != "1000" {
				t.Errorf("unexpected share listing form %v", r.Form)
			}
			_, _ = fmt.Fprint(w, `<?xml version="1.0"?><partial-response><changes>
				<update id="fileList:fileTable"><![CDATA[<a onclick="send('fileTable:12:j_id_2f')">well201.zip</a>]]></update>
				<update id="javax.faces.ViewState:0"><![CDATA[second]]></update>
				</changes></partial-response>`)
			return
		}
		if r.Form.Get(viewState) != "second" || r.Form.Get("fileTable:12:j_id_2f") == "" {
			t.Errorf("download used the wrong row or stale view state: %v", r.Form)
		}
		if invalid.Load() {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = fmt.Fprint(w, "download temporarily unavailable")
			return
		}
		w.Header().Set("Content-Type", "text/html")
		archive := zip.NewWriter(w)
		file, err := archive.Create("well201.shp")
		if err != nil {
			t.Error(err)
			return
		}
		if _, err := fmt.Fprint(file, "fixture"); err != nil {
			t.Error(err)
		}
		if err := archive.Close(); err != nil {
			t.Error(err)
		}
	})
	provider := httptest.NewServer(mux)
	defer provider.Close()
	client := &HTTP{client: provider.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }}
	store, err := artifact.New(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	result, err := client.AcquireShare(context.Background(), provider.URL+"/link/fixture", "well201.zip", store)
	if err != nil || result.Artifact.Size < 20 {
		t.Fatalf("download from share failed: %+v %v", result, err)
	}
	releases := 0
	limited := client.WithPermit(func(context.Context) (func(time.Duration) error, error) {
		return func(time.Duration) error {
			releases++
			if releases == 3 {
				return &Failure{Kind: ProviderBudget}
			}
			return nil
		}, nil
	})
	var failure *Failure
	if _, err := limited.AcquireShare(t.Context(), provider.URL+"/link/fixture", "well201.zip", store); !errors.As(err, &failure) || failure.Kind != ProviderBudget {
		t.Fatalf("lost release failure after %d requests: %v", releases, err)
	}
	invalid.Store(true)
	if _, err := client.AcquireShare(t.Context(), provider.URL+"/link/fixture", "well201.zip", store); err == nil {
		t.Fatal("non-ZIP provider error accepted")
	}
	if _, err := client.AcquireShare(context.Background(), provider.URL+"/link/fixture", "well203.zip", store); err == nil {
		t.Fatal("share accepted a missing file")
	}
}

func TestShareDefaultPort(t *testing.T) {
	origin, _ := url.Parse("https://data.example.org/share")
	for _, tc := range []struct {
		url     string
		allowed bool
	}{
		{"https://DATA.example.org:443/files", true}, {"https://data.example.org:8443/files", false}, {"https://elsewhere.example.org/files", false},
	} {
		target, _ := url.Parse(tc.url)
		if sameOrigin(origin, target) != tc.allowed {
			t.Errorf("sameOrigin %s", tc.url)
		}
	}
}
