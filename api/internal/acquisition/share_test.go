package acquisition

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
)

func TestShareFollowsSessionAndExactFileSelection(t *testing.T) {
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
		w.Header().Set("Content-Type", "application/zip")
		_, _ = fmt.Fprint(w, "PK has fixture bytes")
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
	if err != nil || result.Artifact.Size != 20 {
		t.Fatalf("download from share failed: %+v %v", result, err)
	}
	if _, err := client.AcquireShare(context.Background(), provider.URL+"/link/fixture", "well203.zip", store); err == nil {
		t.Fatal("share accepted a missing file")
	}
}
