package artifact

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Lease pins the volume from the first cache lookup until the caller has
// either persisted its checkpoint or abandoned the input. Closing the file
// releases the lock, including on worker exit. Workers share a Linux volume.
func (s *Store) Lease(ctx context.Context) (*os.File, error) {
	file, err := s.root.Open(".")
	if err != nil {
		return nil, err
	}
	return waitLock(ctx, file, syscall.LOCK_SH)
}

// LockResource serializes a resolved download across processes without using
// a provider connection while waiting. A bounded set of lock files avoids
// unlinking a lock that still has waiters. Cache keys use the entire digest.
func (s *Store) LockResource(ctx context.Context, digest [32]byte) (*os.File, error) {
	file, err := s.root.OpenFile(".lock-"+key(digest)[:3], os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	return waitLock(ctx, file, syscall.LOCK_EX)
}

func waitLock(ctx context.Context, file *os.File, mode int) (*os.File, error) {
	for {
		err := ctx.Err()
		if err == nil {
			err = syscall.Flock(int(file.Fd()), mode|syscall.LOCK_NB)
		}
		if err == nil {
			return file, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = file.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			_ = file.Close()
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

var pendingFile = regexp.MustCompile(`^\.pending-[A-Z2-7]{26}$`)

// Prune is deliberately opportunistic. An idle volume and a fresh snapshot of
// recovery references are both required. A busy or pinned volume can exceed
// its target until work drains. Publication manifests stay in PostgreSQL.
func (s *Store) Prune(ctx context.Context, age time.Duration, capacity int64, protected func() ([][]byte, error)) error {
	if age <= 0 || capacity <= 0 {
		return errors.New("invalid cache retention settings")
	}
	d, err := s.root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	if err := syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil
		}
		return err
	}
	digests, err := protected()
	if err != nil {
		return err
	}
	keep := make(map[string]bool, len(digests))
	for _, digest := range digests {
		keep[hex.EncodeToString(digest)] = true
	}
	entries, err := d.ReadDir(-1)
	if err != nil {
		return err
	}
	var used int64
	var candidates []os.FileInfo
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		if !entry.Type().IsRegular() {
			continue
		}
		if pendingFile.MatchString(name) {
			if err := s.root.Remove(name); err != nil {
				return err
			}
			continue
		}
		if len(name) != 64 || strings.ToLower(name) != name {
			continue
		}
		if _, err := hex.DecodeString(name); err != nil {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		used += info.Size()
		if !keep[name] {
			candidates = append(candidates, info)
		}
	}
	slices.SortFunc(candidates, func(a, b os.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	cutoff := time.Now().Add(-age)
	for _, item := range candidates {
		if used <= capacity && !item.ModTime().Before(cutoff) {
			break
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.root.Remove(item.Name()); err != nil {
			return err
		}
		used -= item.Size()
	}
	return nil
}
