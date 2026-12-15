package acquisition

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
)

func TestShareFollowsSessionAndExactFileSelection(t *testing.T) {
	var invalid, inspecting atomic.Bool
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
				<update id="fileList:fileTable"><![CDATA[<a onclick="send('fileTable:12:j_id_2f')">well201.zip</a><a onclick="send('fileTable:14:download')">well001</a>]]></update>
				<update id="javax.faces.ViewState:0"><![CDATA[second]]></update>
				</changes></partial-response>`)
			return
		}
		row := "fileTable:12:j_id_2f"
		if inspecting.Load() {
			row = "fileTable:14:download"
		}
		if r.Form.Get(viewState) != "second" || r.Form.Get(row) == "" {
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
	var downloaded int64
	client.Progress = func(done, _ int64) { downloaded = done }
	codes, err := client.ShareCounties(t.Context(), provider.URL+"/link/fixture", "well{county}.zip")
	if err != nil || len(codes) != 1 || codes[0] != "201" {
		t.Fatalf("county listing %v %v", codes, err)
	}
	if _, err := client.ShareCounties(t.Context(), provider.URL+"/link/fixture", "missing{county}.zip"); err == nil {
		t.Fatal("empty listing accepted")
	}
	result, err := client.AcquireShare(context.Background(), provider.URL+"/link/fixture", "well201.zip", store)
	if err != nil || result.Artifact.Size < 20 {
		t.Fatalf("download from share failed: %+v %v", result, err)
	}
	if downloaded == 0 || downloaded != result.Artifact.Size {
		t.Fatalf("downloaded %d bytes, artifact contains %d", downloaded, result.Artifact.Size)
	}
	inspecting.Store(true)
	sample, err := client.AcquireSample(t.Context(), registry.Retrieval{Adapter: registry.GoAnywhere, Endpoint: provider.URL + "/link/fixture", ArchiveMember: "well{county}"}, 4096, store)
	if err != nil || sample != result.Artifact {
		t.Fatalf("extensionless ZIP sample %v, err %v", sample, err)
	}
	inspecting.Store(false)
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
	inspecting.Store(true)
	if _, err := client.AcquireSample(t.Context(), registry.Retrieval{Adapter: registry.GoAnywhere, Endpoint: provider.URL + "/link/fixture", ArchiveMember: "well{county}"}, 4096, store); err == nil {
		t.Fatal("extensionless non-ZIP share accepted")
	}
	inspecting.Store(false)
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

func TestShareSampleMatchesFirstTemplateOnly(t *testing.T) {
	page := []byte(`<partial-response><changes><update id="fileTable"><![CDATA[
 <a onclick="send('fileTable:91:link')">road+201.zip</a>
 <a onclick="send('fileTable:11:link')">road+001-bad.zip</a>
 <a onclick="send('fileTable:12:link')">road+003.zip</a>
 <a onclick="send('fileTable:13:link')">road+ABC</a>
 ]]></update></changes></partial-response>`)
	for _, tc := range []struct{ member, want string }{{"road+{county}.zip", "fileTable:12:link"}, {"road+{county}", "fileTable:13:link"}, {"road+201.zip", "fileTable:91:link"}, {"road+{county}.csv", ""}, {"road+{county}Xzip", ""}} {
		listing, err := parseSharePage(page, "secret")
		if err != nil {
			t.Fatal(err)
		}
		click := listing.selectFile(tc.member)
		if click != tc.want {
			t.Errorf("sample %q selected %q, error %v", tc.member, click, err)
		}
	}
}

func TestExactShareFileOnFullPage(t *testing.T) {
	var page strings.Builder
	page.WriteString(`<partial-response><changes><update id="fileTable"><![CDATA[`)
	for i := range 1000 {
		fmt.Fprintf(&page, `<a onclick="send('fileTable:%d:link')">well%03d.zip</a>`, i, i)
	}
	page.WriteString(`]]></update></changes></partial-response>`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = fmt.Fprint(w, `<form id="fileList" action="/files"><input name="javax.faces.ViewState" value="first"></form>`)
		} else {
			_, _ = fmt.Fprint(w, page.String())
		}
	}))
	defer server.Close()
	client := &HTTP{client: server.Client(), policy: Policy{Attempts: 1}, validate: func(string) error { return nil }}
	store, err := artifact.New(t.TempDir(), 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	_, listErr := client.ShareCounties(t.Context(), server.URL, "well{county}.zip")
	_, sampleErr := client.AcquireShare(t.Context(), server.URL, "well{county}.zip", store)
	for _, failure := range []error{listErr, sampleErr} {
		var reason *Failure
		if !errors.As(failure, &reason) || reason.Kind != Incomplete {
			t.Fatalf("expected incomplete listing: %v", failure)
		}
	}
	listing, parseFailure := parseSharePage([]byte(page.String()), "fixture")
	if parseFailure != nil || listing.selectFile("well999.zip") != "fileTable:999:link" {
		t.Fatalf("exact file rejected: %v", parseFailure)
	}
	if codes := listing.counties("well{county}.zip"); len(codes) != 0 {
		t.Fatal("used possibly truncated listing for discovery")
	}
}
