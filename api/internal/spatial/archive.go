package spatial

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"slices"
	"strings"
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

// ExtractZIP extracts into an isolated caller-owned directory. Callers remove that
// directory on all outcomes. It returns only names of fully verified regular files.
func ExtractZIP(ctx context.Context, reader io.ReaderAt, size int64, directory string, limits ZipLimits) ([]string, error) {
	if limits.Entries < 1 || limits.Bytes < 1 || limits.Bytes == math.MaxInt64 {
		return nil, ErrArchiveSize
	}
	archive, err := zip.NewReader(reader, size)
	if errors.Is(err, zip.ErrInsecurePath) {
		return nil, ErrArchivePath
	}
	if err != nil {
		return nil, fmt.Errorf("open ZIP archive: %w", err)
	}
	if len(archive.File) > limits.Entries {
		return nil, ErrArchiveSize
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, fmt.Errorf("open extraction directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	names := make([]string, 0, len(archive.File))
	remaining := limits.Bytes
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
		if file.UncompressedSize64 > uint64(remaining) {
			return nil, ErrArchiveSize
		}
		n, err := extractEntry(ctx, root, name, file, remaining)
		if err != nil {
			return nil, err
		}
		remaining -= n
		names = append(names, name)
	}
	return names, nil
}

func extractEntry(ctx context.Context, root *os.Root, name string, file *zip.File, limit int64) (int64, error) {
	if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
		return 0, err
	}
	reader, err := file.Open()
	if err != nil {
		return 0, err
	}
	defer func() { _ = reader.Close() }()
	output, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(output, io.LimitReader(cancelReader{ctx, reader}, limit+1))
	closeErr := output.Close()
	if copyErr != nil || closeErr != nil {
		return 0, errors.Join(copyErr, closeErr)
	}
	if n > limit {
		return 0, ErrArchiveSize
	}
	if uint64(n) != file.UncompressedSize64 {
		return 0, errors.New("archive member length mismatch")
	}
	return n, nil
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
