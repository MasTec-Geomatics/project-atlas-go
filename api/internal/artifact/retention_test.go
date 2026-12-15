package artifact

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLeasesAndRetention(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	open := func() *Store {
		s, err := New(dir, 128)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	s, peer := open(), open()
	add := func(text string) Artifact {
		a, err := s.Persist(ctx, strings.NewReader(text))
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	pinned, old, extra := add("pinned"), add("expired"), add("extra")
	if err := s.root.Chtimes(key(old.Digest), time.Unix(1, 0), time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if err := s.root.WriteFile(".pending-ABCDEFGHIJKLMNOPQRSTUVWXYZ", []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.root.WriteFile("other", []byte("unrelated"), 0o600); err != nil {
		t.Fatal(err)
	}
	protect := func() ([][]byte, error) { return [][]byte{pinned.Digest[:]}, nil }
	lease, err := s.Lease(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := peer.Prune(ctx, time.Hour, 6, protect); err != nil {
		t.Fatal(err)
	}
	if _, err := s.root.Stat(key(old.Digest)); err != nil {
		t.Fatal("cleanup raced lease", err)
	}
	lock, err := s.LockResource(ctx, pinned.Digest)
	if err != nil {
		t.Fatal(err)
	}
	wait, stop := context.WithTimeout(ctx, 30*time.Millisecond)
	defer stop()
	if _, err := peer.LockResource(wait, pinned.Digest); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := peer.LockResource(ctx, pinned.Digest)
	if err != nil {
		t.Fatal(err)
	}
	_ = next.Close()
	_ = lease.Close()
	failure := func() ([][]byte, error) { return nil, io.ErrUnexpectedEOF }
	if err := peer.Prune(ctx, time.Hour, 6, failure); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	if _, err := s.root.Stat(key(old.Digest)); err != nil {
		t.Fatal(err)
	}
	if err := peer.Prune(ctx, time.Hour, 6, protect); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{key(old.Digest), key(extra.Digest), ".pending-ABCDEFGHIJKLMNOPQRSTUVWXYZ"} {
		if _, err := s.root.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("did not reclaim %s: %v", name, err)
		}
	}
	for _, name := range []string{key(pinned.Digest), "other"} {
		if _, err := s.root.Stat(name); err != nil {
			t.Fatalf("lost %s: %v", name, err)
		}
	}
	if err := peer.Prune(ctx, time.Hour, 1, func() ([][]byte, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.root.Stat(key(pinned.Digest)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("released pin still occupies capacity")
	}
}

func TestRepairContentAndCleanupFailedWrite(t *testing.T) {
	s, err := New(t.TempDir(), 16)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, err := s.Persist(t.Context(), io.MultiReader(strings.NewReader("half"), noSpace{})); !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	a, err := s.Persist(t.Context(), strings.NewReader("correct"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.root.Chmod(key(a.Digest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.root.WriteFile(key(a.Digest), []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Persist(t.Context(), strings.NewReader("correct")); err != nil {
		t.Fatal(err)
	}
	f, err := s.OpenVerified(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	d, err := s.root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	names, err := d.Readdirnames(-1)
	if err != nil || len(names) != 1 {
		t.Fatalf("left partial files: %v %v", names, err)
	}
}

type noSpace struct{}

func (noSpace) Read([]byte) (int, error) { return 0, syscall.ENOSPC }
