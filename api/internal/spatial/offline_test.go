package spatial

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

type unavailableDisk struct{}

func (unavailableDisk) Write([]byte) (int, error) { return 0, syscall.ENOSPC }

func TestTransformRetainsDiskFailureWhenChildExits(t *testing.T) {
	directory := t.TempDir()
	binary := filepath.Join(directory, "ogr2ogr")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf data\nexit 3\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	err := Transform(t.Context(), binary, directory, "GeoJSON", "", 1024, unavailableDisk{})
	if !errors.Is(err, syscall.ENOSPC) || !errors.Is(err, ErrTransform) {
		t.Fatalf("lost storage failure: %v", err)
	}
}

func TestOfflineGDALCommands(t *testing.T) {
	directory := t.TempDir()
	binary := filepath.Join(directory, "fixture")
	t.Setenv("ATLAS_TEST_TOKEN", "fixture")
	if err := os.WriteFile(binary, []byte(`#!/bin/sh
set -eu
test "$GDAL_CONFIG_FILE" = /dev/null
test "$PROJ_NETWORK" = OFF
test "$GDAL_PAM_ENABLED" = NO
test "$GML_SKIP_RESOLVE_ELEMS" = ALL
test "$GML_DOWNLOAD_SCHEMA" = NO
test "$GML_DOWNLOAD_WFS_SCHEMA" = NO
test "$GML_USE_SCHEMA_IMPORT" = NO
test "$GML_EXPOSE_GML_ID" = YES
test -z "${ATLAS_TEST_TOKEN:-}"
printf '{"driverShortName":"GML","layers":[{"name":"water","fields":[]}]}'
`), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Transform(t.Context(), binary, directory, "GML", "", 1024, io.Discard); err != nil {
		t.Errorf("transform environment: %v", err)
	}
	if _, err := readMetadata(t.Context(), binary, directory, "GML"); err != nil {
		t.Errorf("metadata environment: %v", err)
	}
}

type interruptedReader struct {
	*bytes.Reader
	cancel context.CancelFunc
}

func (r interruptedReader) ReadAt(data []byte, offset int64) (int, error) {
	n, err := r.Reader.ReadAt(data, offset)
	r.cancel()
	return n, err
}

func TestLocalDatasetCopyBoundAndCancellation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample")
	if err := CopyDataset(t.Context(), bytes.NewReader([]byte("abcde")), 3, path); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "abc" {
		t.Fatalf("unbounded copy %q %v", data, err)
	}
	if err := CopyDataset(t.Context(), bytes.NewReader([]byte("abc")), 5, filepath.Join(dir, "short")); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short input: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	data := make([]byte, 1<<20)
	interrupted := filepath.Join(dir, "interrupted")
	if err := CopyDataset(ctx, interruptedReader{bytes.NewReader(data), cancel}, int64(len(data)), interrupted); !errors.Is(err, context.Canceled) {
		t.Fatalf("ignored cancellation %v", err)
	}
	if info, err := os.Stat(interrupted); err != nil || info.Size() >= int64(len(data)) {
		t.Fatalf("copied entire input %v %v", info, err)
	}
}
