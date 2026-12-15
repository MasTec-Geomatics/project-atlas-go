package spatial

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"testing"
)

func TestZipExtractionRejectsTraversalLinksAndExpansion(t *testing.T) {
	for _, tc := range []struct {
		name, entry, body string
		mode              fs.FileMode
		expected          error
	}{
		{"safe", "sub/counties.gpkg", "data", 0o600, nil},
		{"parent", "../outside.gpkg", "data", 0o600, ErrArchivePath},
		{"absolute", "/outside.gpkg", "data", 0o600, ErrArchivePath},
		{"windows", "sub\\outside.gpkg", "data", 0o600, ErrArchivePath},
		{"link", "counties.gpkg", "/tmp", fs.ModeSymlink | 0o777, ErrArchivePath},
		{"size", "counties.gpkg", "longer than policy", 0o600, ErrArchiveSize},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var input bytes.Buffer
			writer := zip.NewWriter(&input)
			header := &zip.FileHeader{Name: tc.entry, Method: zip.Deflate}
			header.SetMode(tc.mode)
			entry, err := writer.CreateHeader(header)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := entry.Write([]byte(tc.body)); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			files, err := ExtractZIP(context.Background(), bytes.NewReader(input.Bytes()), int64(input.Len()), t.TempDir(), ZipLimits{Entries: 5, Bytes: 8})
			if tc.expected != nil {
				if !errors.Is(err, tc.expected) {
					t.Fatalf("expected %v, got %v", tc.expected, err)
				}
			} else if err != nil || len(files) != 1 || files[0] != tc.entry {
				t.Fatalf("unexpected extraction: %v, %v", files, err)
			}
		})
	}
}

func TestDatasetDiscoveryRejectsAmbiguousArchives(t *testing.T) {
	files := []string{"ancillary/readme.txt", "folder/first.shp", "folder/second.shp"}
	if _, err := SelectDataset(files, "ESRI Shapefile", ""); !errors.Is(err, ErrDatasetSelection) {
		t.Fatalf("unexpected ambiguous result: %v", err)
	}
	if got, err := SelectDataset(files, "ESRI Shapefile", "second.shp"); err != nil || got != "folder/second.shp" {
		t.Fatalf("selected %s, err %v", got, err)
	}
	if got, err := SelectDataset([]string{"data.gdb/a.gdbtable", "data.gdb/b.gdbtable"}, "OpenFileGDB", ""); err != nil || got != "data.gdb" {
		t.Fatalf("selected %s, err %v", got, err)
	}
}

func TestZipProgressCountsWrittenBytesAcrossMembers(t *testing.T) {
	var input bytes.Buffer
	writer := zip.NewWriter(&input)
	const size = 256 << 10
	for _, name := range []string{"a", "b"} {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(make([]byte, size)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	limits := ZipLimits{Entries: 2, Bytes: size * 2}
	var last int64
	var intermediate bool
	_, err := ExtractZIPWithProgress(t.Context(), bytes.NewReader(input.Bytes()), int64(input.Len()), t.TempDir(), limits, func(done, total int64) {
		if total != size*2 || done < last || done > total {
			t.Fatalf("invalid progress %d of %d after %d", done, total, last)
		}
		intermediate = intermediate || (done > 0 && done < size)
		last = done
	})
	if err != nil || !intermediate || last != size*2 {
		t.Fatalf("expected progress within and across entries, got %d, intermediate=%v, %v", last, intermediate, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err = ExtractZIPWithProgress(ctx, bytes.NewReader(input.Bytes()), int64(input.Len()), t.TempDir(), limits, func(done, _ int64) {
		if done > 0 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}

	limits.Bytes--
	_, err = ExtractZIPWithProgress(t.Context(), bytes.NewReader(input.Bytes()), int64(input.Len()), t.TempDir(), limits, func(_, _ int64) {
		t.Fatal("reported progress before checking cumulative size")
	})
	if !errors.Is(err, ErrArchiveSize) {
		t.Fatalf("expected cumulative size error, got %v", err)
	}
}

func TestZipZeroCRC(t *testing.T) {
	for _, body := range []string{"", "unverified"} {
		var buffer bytes.Buffer
		writer := zip.NewWriter(&buffer)
		entry, err := writer.CreateRaw(&zip.FileHeader{Name: "layer.shp", Method: zip.Store, CompressedSize64: uint64(len(body)), UncompressedSize64: uint64(len(body))})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = entry.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		_, err = ExtractZIP(t.Context(), bytes.NewReader(buffer.Bytes()), int64(buffer.Len()), t.TempDir(), ZipLimits{Entries: 1, Bytes: 100})
		if body != "" && !errors.Is(err, zip.ErrChecksum) || body == "" && err != nil {
			t.Fatalf("payload %q: %v", body, err)
		}
	}
}
