package artifact

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
)

var (
	ErrTooLarge = errors.New("artifact exceeds configured size limit")
	ErrCorrupt  = errors.New("artifact size or checksum mismatch")
)

type Artifact struct {
	Digest [sha256.Size]byte
	Size   int64
}

type Store struct {
	root  *os.Root
	limit int64
}

func New(directory string, limit int64) (*Store, error) {
	if !filepath.IsAbs(directory) || limit <= 0 || limit == math.MaxInt64 {
		return nil, errors.New("an absolute artifact directory and a positive bounded size limit are required")
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, fmt.Errorf("create artifact storage: %w", err)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, fmt.Errorf("open artifact storage: %w", err)
	}
	return &Store{root: root, limit: limit}, nil
}

func (s *Store) Limit() int64 { return s.limit }

func (s *Store) Close() error { return s.root.Close() }

func (s *Store) Persist(ctx context.Context, source io.Reader) (Artifact, error) {
	if err := ctx.Err(); err != nil {
		return Artifact{}, err
	}
	lease, err := s.Lease(ctx)
	if err != nil {
		return Artifact{}, err
	}
	defer func() { _ = lease.Close() }()
	temporary := ".pending-" + rand.Text()
	file, err := s.root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return Artifact{}, fmt.Errorf("create temporary artifact: %w", err)
	}
	defer func() {
		_ = file.Close()
		_ = s.root.Remove(temporary)
	}()

	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(contextReader{ctx, source}, s.limit+1))
	if err != nil {
		return Artifact{}, fmt.Errorf("read artifact: %w", err)
	}
	if size > s.limit {
		return Artifact{}, ErrTooLarge
	}
	if err := ctx.Err(); err != nil {
		return Artifact{}, err
	}
	if err := file.Chmod(0o400); err != nil {
		return Artifact{}, fmt.Errorf("protect artifact: %w", err)
	}
	if err := file.Sync(); err != nil {
		return Artifact{}, fmt.Errorf("sync artifact: %w", err)
	}
	if err := file.Close(); err != nil {
		return Artifact{}, fmt.Errorf("close artifact: %w", err)
	}

	directory, err := s.root.Open(".")
	if err != nil {
		return Artifact{}, fmt.Errorf("open artifact directory: %w", err)
	}
	defer func() { _ = directory.Close() }()
	var artifact Artifact
	copy(artifact.Digest[:], hash.Sum(nil))
	artifact.Size = size
	if err := s.root.Link(temporary, key(artifact.Digest)); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return Artifact{}, fmt.Errorf("publish artifact file: %w", err)
		}
		existing, err := s.OpenVerified(ctx, artifact)
		// Repair a damaged object atomically. The new bytes hash to exactly
		// this name and open readers retain their existing file descriptor.
		if errors.Is(err, ErrCorrupt) {
			if err := s.root.Rename(temporary, key(artifact.Digest)); err != nil {
				return Artifact{}, fmt.Errorf("repair artifact: %w", err)
			}
		} else if err != nil {
			return Artifact{}, err
		} else if err := existing.Close(); err != nil {
			return Artifact{}, fmt.Errorf("close reused artifact: %w", err)
		}
	}
	if err := directory.Sync(); err != nil {
		return Artifact{}, fmt.Errorf("sync artifact directory: %w", err)
	}
	return artifact, nil
}

func (s *Store) OpenVerified(ctx context.Context, artifact Artifact) (*os.File, error) {
	if artifact.Size < 0 || artifact.Size > s.limit {
		return nil, ErrCorrupt
	}
	file, err := s.root.Open(key(artifact.Digest))
	if err != nil {
		return nil, fmt.Errorf("open artifact: %w", err)
	}
	if err := verify(ctx, file, artifact); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

func verify(ctx context.Context, file *os.File, artifact Artifact) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != artifact.Size {
		return ErrCorrupt
	}
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(contextReader{ctx, file}, artifact.Size+1))
	if err != nil {
		return err
	}
	if size != artifact.Size || [sha256.Size]byte(hash.Sum(nil)) != artifact.Digest {
		return ErrCorrupt
	}
	_, err = file.Seek(0, io.SeekStart)
	return err
}

func key(digest [sha256.Size]byte) string {
	return hex.EncodeToString(digest[:])
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
