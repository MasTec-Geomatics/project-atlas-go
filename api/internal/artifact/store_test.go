package artifact

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestPersistAndVerifyConcurrentReuse(t *testing.T) {
	root := t.TempDir()
	store, err := New(root, 7)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	results := make(chan Artifact, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a, err := store.Persist(ctx, strings.NewReader("payload"))
			if err != nil {
				t.Error(err)
				return
			}
			results <- a
		}()
	}
	wg.Wait()
	close(results)
	if len(results) != 2 {
		t.Fatalf("expected two artifacts, got %d", len(results))
	}
	first, second := <-results, <-results
	if first != second || first.Size != 7 {
		t.Fatalf("unexpected artifacts %v %v", first, second)
	}
	reader, err := store.OpenVerified(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	body, err := io.ReadAll(reader)
	if err != nil || string(body) != "payload" {
		t.Fatalf("unexpected bytes %q: %v", body, err)
	}

	path := filepath.Join(root, key(first.Digest))
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.OpenVerified(ctx, first); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt artifact was not rejected: %v", err)
	}
}

func TestIncompleteWritesLeaveNoArtifact(t *testing.T) {
	root := t.TempDir()
	store, err := New(root, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.Persist(context.Background(), strings.NewReader("larger")); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversize artifact was not rejected: %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.Persist(canceled, strings.NewReader("data")); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled artifact was not rejected: %v", err)
	}
	if err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			t.Errorf("unexpected artifact or temporary file %s", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCannotPublishWithoutDirectorySyncHandle(t *testing.T) {
	root := t.TempDir()
	store, err := New(root, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if err := os.Chmod(root, 0o300); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(root, 0o700) }()
	if dir, err := store.root.Open("."); err == nil {
		_ = dir.Close()
		t.Skip("filesystem allows directory reads despite mode")
	}
	if _, err := store.Persist(t.Context(), strings.NewReader("payload")); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected artifact: %v %v", entries, err)
	}
}
