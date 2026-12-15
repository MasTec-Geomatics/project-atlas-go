package spatial

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/inspection"
)

// Inspect reads metadata from an already verified local artifact. The caller
// owns the fresh scratch directory and removes it on every outcome.
func Inspect(ctx context.Context, binary, directory string, file *os.File, size int64, hint, member string, limits ZipLimits, progress inspection.Progress) (inspection.Result, error) {
	if err := ctx.Err(); err != nil {
		return inspection.Result{}, err
	}
	if !filepath.IsAbs(binary) || !filepath.IsAbs(directory) || size <= 0 {
		return inspection.Result{}, ErrDatasetSelection
	}
	if progress == nil {
		progress = func(string, int64, int64) {}
	}
	var header [64]byte
	n, err := file.ReadAt(header[:], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return inspection.Result{}, err
	}
	var dataset, driver string
	if bytes.HasPrefix(header[:n], []byte("PK")) {
		names, err := ExtractZIPWithProgress(ctx, file, size, directory, limits, func(done, total int64) { progress("unzipping", done, total) })
		if err != nil {
			return inspection.Result{}, err
		}
		name, format, err := inspectMember(names, hint, member)
		if err != nil {
			return inspection.Result{}, err
		}
		dataset, driver = filepath.Join(directory, name), format
	} else {
		if member != "" {
			return inspection.Result{}, ErrDatasetSelection
		}
		dataset, driver, err = inspectFile(ctx, file, size, directory, header[:n], hint)
		if err != nil {
			return inspection.Result{}, err
		}
	}
	progress("reading", -1, -1)
	return readMetadata(ctx, binary, dataset, driver)
}

// Match Python's format preference. Delegate ambiguity and archive member
// selection to the same function used for publication.
func inspectMember(names []string, hint, member string) (string, string, error) {
	for _, format := range []struct{ driver, suffix string }{
		{"ESRI Shapefile", ".shp"}, {"GPKG", ".gpkg"}, {"OpenFileGDB", ".gdb"}, {"GeoJSON", ".geojson"}, {"OSM", ".pbf"}, {"FlatGeobuf", ".fgb"},
	} {
		if (hint != "" && hint != format.driver) || (member != "" && !strings.EqualFold(filepath.Ext(member), format.suffix)) {
			continue
		}
		for _, name := range names {
			if strings.EqualFold(filepath.Ext(name), format.suffix) || (format.driver == "OpenFileGDB" && strings.Contains(strings.ToLower(name), ".gdb/")) {
				selected, err := SelectDataset(names, format.driver, member)
				// A county share can contain several shapefiles in one directory.
				// GDAL exposes each as a layer when it opens that directory.
				if err != nil && format.driver == "ESRI Shapefile" && member == "" {
					dir := filepath.Dir(name)
					for _, other := range names {
						if strings.EqualFold(filepath.Ext(other), ".shp") && filepath.Dir(other) != dir {
							return "", "", ErrDatasetSelection
						}
					}
					return dir, format.driver, nil
				}
				if err != nil {
					return "", "", err
				}
				return selected, format.driver, nil
			}
		}
	}
	return "", "", ErrDatasetSelection
}

func inspectFile(ctx context.Context, file *os.File, size int64, directory string, header []byte, hint string) (string, string, error) {
	// Match a local driver before opening. In particular never let GDAL
	// interpret a VRT or a connection descriptor as another data source.
	if hint == "" {
		switch {
		case bytes.HasPrefix(header, []byte("SQLite format 3\x00")):
			hint = "GPKG"
		case bytes.HasPrefix(header, []byte("fgb")):
			hint = "FlatGeobuf"
		case bytes.Contains(header, []byte("OSMHeader")), bytes.Contains(header, []byte("<osm")):
			hint = "OSM"
		case bytes.HasPrefix(bytes.TrimSpace(bytes.TrimPrefix(header, []byte("\xef\xbb\xbf"))), []byte("{")):
			hint = "GeoJSON"
		}
	}
	suffix := map[string]string{"GPKG": ".gpkg", "FlatGeobuf": ".fgb", "GeoJSON": ".geojson", "ESRIJSON": ".json", "GML": ".gml", "OSM": ".pbf"}[hint]
	if suffix == "" {
		return "", "", ErrDatasetSelection
	}
	if hint == "OSM" && bytes.Contains(header, []byte("<osm")) {
		suffix = ".osm"
	}
	dataset := filepath.Join(directory, "input"+suffix)
	out, err := os.OpenFile(dataset, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", "", err
	}
	_, copyErr := io.CopyN(out, cancelReader{ctx, io.NewSectionReader(file, 0, size)}, size)
	return dataset, hint, errors.Join(copyErr, out.Close())
}

func readMetadata(ctx context.Context, binary, dataset, driver string) (inspection.Result, error) {
	cmd := exec.CommandContext(ctx, binary, "-ro", "-json", "-so", "-al", "-nomd", "-nocount", "-noextent", "-if", driver, dataset)
	cmd.Dir = filepath.Dir(dataset)
	cmd.Env = []string{"PROJ_NETWORK=OFF", "GDAL_PAM_ENABLED=NO", "LC_ALL=C", "GML_SKIP_RESOLVE_ELEMS=ALL", "GML_DOWNLOAD_SCHEMA=NO", "GML_DOWNLOAD_WFS_SCHEMA=NO", "GML_USE_SCHEMA_IMPORT=NO", "GML_EXPOSE_GML_ID=YES"}
	if driver == "OSM" {
		config, err := os.CreateTemp(cmd.Dir, ".atlas-osm-")
		if err != nil {
			return inspection.Result{}, err
		}
		defer func() { _ = os.Remove(config.Name()) }()
		_, writeErr := config.Write(osmConfig)
		if err := errors.Join(writeErr, config.Close()); err != nil {
			return inspection.Result{}, err
		}
		cmd.Env = append(cmd.Env, "OSM_CONFIG_FILE="+config.Name())
	}
	cmd.WaitDelay = 2 * time.Second
	var data bytes.Buffer
	output := &boundedWriter{output: &data, remaining: 2 << 20}
	cmd.Stdout = output
	err := cmd.Run()
	switch {
	case ctx.Err() != nil:
		return inspection.Result{}, ctx.Err()
	case output.overflow:
		return inspection.Result{}, ErrTransformSize
	case err != nil:
		return inspection.Result{}, ErrTransform
	}
	return decodeMetadata(data.Bytes(), driver)
}

func decodeMetadata(data []byte, driver string) (inspection.Result, error) {
	var response struct {
		Driver string `json:"driverShortName"`
		Layers []struct {
			Name   string
			Fields []struct{ Name string }
		}
	}
	if !utf8.Valid(data) || json.Unmarshal(data, &response) != nil || response.Driver != driver || len(response.Layers) == 0 || len(response.Layers) > 512 {
		return inspection.Result{}, ErrTransform
	}
	if driver == "GML" {
		driver = "WFS"
	}
	result := inspection.Result{Format: driver}
	for _, item := range response.Layers {
		if !validMetadataName(item.Name) || strings.HasPrefix(item.Name, "-") || len(item.Fields) > 4096 {
			return inspection.Result{}, ErrTransform
		}
		layer := inspection.Layer{Name: item.Name, Fields: make([]string, 0, len(item.Fields))}
		for _, field := range item.Fields {
			if !validMetadataName(field.Name) {
				return inspection.Result{}, ErrTransform
			}
			layer.Fields = append(layer.Fields, field.Name)
		}
		result.Layers = append(result.Layers, layer)
	}
	return result, nil
}

func validMetadataName(name string) bool {
	return len(name) <= 512 && strings.TrimSpace(name) != "" && !strings.ContainsFunc(name, unicode.IsControl)
}
