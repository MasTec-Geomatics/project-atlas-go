package spatial

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestZipZstandard(t *testing.T) {
	for _, method := range []uint16{20, 93} {
		var input bytes.Buffer
		writer := zip.NewWriter(&input)
		writer.RegisterCompressor(method, zstd.ZipCompressor(zstd.WithEncoderConcurrency(1)))
		entry, err := writer.CreateHeader(&zip.FileHeader{Name: "map.gpkg", Method: method})
		if err != nil {
			t.Fatal(err)
		}
		payload := bytes.Repeat([]byte("map"), 50000)
		if _, err := entry.Write(payload); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		limits := ZipLimits{Entries: 1, Bytes: int64(len(payload))}
		files, err := ExtractZIP(t.Context(), bytes.NewReader(input.Bytes()), int64(input.Len()), dir, limits)
		if err != nil || len(files) != 1 {
			t.Fatalf("method %d: %v", method, err)
		}
		got, err := os.ReadFile(filepath.Join(dir, files[0]))
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("method %d: incorrect output: %v", method, err)
		}
		limits.Bytes--
		if _, err := ExtractZIP(t.Context(), bytes.NewReader(input.Bytes()), int64(input.Len()), t.TempDir(), limits); !errors.Is(err, ErrArchiveSize) {
			t.Fatalf("method %d: extraction limit ignored: %v", method, err)
		}
		limits.Bytes++
		bad := bytes.Clone(input.Bytes())
		copy(bad[30+len("map.gpkg"):], "BAD!")
		if _, err := ExtractZIP(t.Context(), bytes.NewReader(bad), int64(len(bad)), t.TempDir(), limits); err == nil {
			t.Fatalf("method %d: damaged frame accepted", method)
		}
	}
}
