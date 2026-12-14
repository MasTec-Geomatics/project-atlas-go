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
