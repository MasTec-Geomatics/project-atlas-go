package spatial

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/klauspost/compress/zstd"
)

var (
	ErrArchivePath      = errors.New("archive contains a disallowed member")
	ErrArchiveSize      = errors.New("archive exceeds extraction limits")
	ErrDatasetSelection = errors.New("insufficient information to select one dataset")
)

type ZipLimits struct {
	Entries int
	Bytes   int64
}

// Keep codec registration per archive. Method 20 is the historical Zstandard
// identifier. The streaming decoder limits its memory window independently
// of the archive's much larger cumulative output limit.
func openZIP(ctx context.Context, reader io.ReaderAt, size int64) (*zip.Reader, error) {
	archive, err := zip.NewReader(reader, size)
	if err != nil {
		return nil, err
	}
	decompress := zstd.ZipDecompressor(zstd.WithDecoderMaxWindow(64 << 20))
	decode := func(r io.Reader) io.ReadCloser { return decompress(cancelReader{ctx, r}) }
	archive.RegisterDecompressor(zstd.ZipMethodWinZip, decode)
	archive.RegisterDecompressor(20, decode)
	return archive, nil
}

// ExtractZIP extracts into an isolated caller-owned directory. Callers remove that
// directory on all outcomes. It returns only names of fully verified regular files.
func ExtractZIP(ctx context.Context, reader io.ReaderAt, size int64, directory string, limits ZipLimits) ([]string, error) {
	return ExtractZIPWithProgress(ctx, reader, size, directory, limits, nil)
}

// ExtractZIPWithProgress reports uncompressed bytes written across all files.
func ExtractZIPWithProgress(ctx context.Context, reader io.ReaderAt, size int64, directory string, limits ZipLimits, report func(done, total int64)) ([]string, error) {
	if limits.Entries < 1 || limits.Bytes < 1 || limits.Bytes == math.MaxInt64 {
		return nil, ErrArchiveSize
	}
	archive, err := openZIP(ctx, reader, size)
	if errors.Is(err, zip.ErrInsecurePath) {
		return nil, ErrArchivePath
	}
	if err != nil {
		return nil, fmt.Errorf("open ZIP archive: %w", err)
	}
	if len(archive.File) > limits.Entries {
		return nil, ErrArchiveSize
	}
	progress := &zipProgress{report: report}
	for _, file := range archive.File {
		if file.Mode().IsDir() {
			continue
		}
		if file.UncompressedSize64 > uint64(limits.Bytes-progress.total) {
			return nil, ErrArchiveSize
		}
		progress.total += int64(file.UncompressedSize64)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, fmt.Errorf("open extraction directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	names := make([]string, 0, len(archive.File))
	for _, file := range archive.File {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(file.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:\x00") {
			return nil, ErrArchivePath
		}
		mode := file.Mode()
		if mode.IsDir() {
			if err := root.MkdirAll(name, 0o700); err != nil {
				return nil, err
			}
			continue
		}
		if !mode.IsRegular() {
			return nil, ErrArchivePath
		}
		if err := extractEntry(ctx, root, name, file, progress); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	if report != nil {
		report(progress.done, progress.total)
	}
	return names, nil
}

type zipProgress struct {
	done, total int64
	report      func(done, total int64)
}

func (p *zipProgress) Write(b []byte) (int, error) {
	p.done += int64(len(b))
	// Only report completion after all CRC and close checks succeed.
	if p.report != nil && p.done < p.total {
		p.report(p.done, p.total)
	}
	return len(b), nil
}

func extractEntry(ctx context.Context, root *os.Root, name string, file *zip.File, progress *zipProgress) error {
	if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
		return err
	}
	reader, err := file.Open()
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()
	output, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	limit := int64(file.UncompressedSize64)
	// archive/zip treats a zero CRC without a descriptor as unspecified.
	// Verify that case explicitly before a load can checkpoint the archive.
	sink := io.MultiWriter(output, progress)
	checksum := crc32.NewIEEE()
	if file.CRC32 == 0 {
		sink = io.MultiWriter(sink, checksum)
	}
	n, copyErr := io.Copy(sink, io.LimitReader(cancelReader{ctx, reader}, limit+1))
	closeErr := output.Close()
	if copyErr != nil || closeErr != nil {
		return errors.Join(copyErr, closeErr)
	}
	if file.CRC32 == 0 && checksum.Sum32() != 0 {
		return zip.ErrChecksum
	}
	if n > limit {
		return ErrArchiveSize
	}
	if uint64(n) != file.UncompressedSize64 {
		return errors.New("archive member length mismatch")
	}
	return nil
}

type cancelReader struct {
	ctx context.Context
	io.Reader
}

func (r cancelReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(buffer)
}

func SelectDataset(files []string, driver, member string) (string, error) {
	extension := map[string]string{
		"ESRI Shapefile": ".shp", "GPKG": ".gpkg", "OpenFileGDB": ".gdb",
		"OSM": ".pbf", "GeoJSON": ".geojson", "FlatGeobuf": ".fgb", "ESRIJSON": ".json",
	}[driver]
	if extension == "" {
		return "", ErrDatasetSelection
	}
	var candidates []string
	for _, file := range files {
		dataset := file
		if driver == "OpenFileGDB" {
			parts := strings.Split(file, "/")
			for i, part := range parts {
				if strings.EqualFold(path.Ext(part), extension) {
					dataset = strings.Join(parts[:i+1], "/")
					break
				}
			}
		}
		if strings.EqualFold(path.Ext(dataset), extension) && !slices.Contains(candidates, dataset) &&
			(member == "" || strings.EqualFold(member, dataset) || strings.EqualFold(member, path.Base(dataset))) {
			candidates = append(candidates, dataset)
		}
	}
	if len(candidates) != 1 {
		return "", ErrDatasetSelection
	}
	return candidates[0], nil
}
