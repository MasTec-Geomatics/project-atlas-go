package acquisition

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
)

func TestStalledDownloadHonorsCancellationAndDeadline(t *testing.T) {
	for _, want := range []FailureKind{Canceled, Deadline} {
		t.Run(string(want), func(t *testing.T) {
			done := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(done)
				_, _ = io.WriteString(w, "partial")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}))
			defer server.Close()
			dir := t.TempDir()
			store, err := artifact.New(dir, 1024)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = store.Close() }()
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			var started bool
			client := &HTTP{
				client: server.Client(), validate: func(string) error { return nil }, policy: Policy{Attempts: 3},
				Progress: func(n, _ int64) {
					if n > 0 {
						started = true
						if want == Canceled {
							cancel()
						}
					}
				},
			}
			result, err := client.Acquire(ctx, server.URL, store)
			var failure *Failure
			if !started || !errors.As(err, &failure) || failure.Kind != want || result.Attempts != 1 {
				t.Fatalf("stalled transfer started=%t, result=%+v, err=%v", started, result, err)
			}
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("transfer still open")
			}
			files, err := os.ReadDir(dir)
			if err != nil || len(files) > 0 {
				t.Fatalf("partial file retained: %v %v", files, err)
			}
		})
	}
}
