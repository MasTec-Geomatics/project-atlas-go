package spatial

import (
	"context"
	_ "embed"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
)

//go:embed osmconf.ini
var osmConfig []byte

var (
	ErrTransform     = errors.New("GDAL transform failed")
	ErrTransformSize = errors.New("GDAL transform exceeds output size limit")
)

// Transform streams local vector features as WGS84 GeoJSON sequence. The caller
// treats the output as provisional until the command exits successfully.
func Transform(ctx context.Context, binary, dataset, driver, layer string, limit int64, output io.Writer) error {
	drivers := []string{"ESRI Shapefile", "GPKG", "OpenFileGDB", "OSM", "GeoJSON", "FlatGeobuf", "ESRIJSON", "GML"}
	if !filepath.IsAbs(binary) || !filepath.IsAbs(dataset) || !slices.Contains(drivers, driver) ||
		strings.HasPrefix(layer, "-") || strings.ContainsFunc(layer, unicode.IsControl) || limit <= 0 {
		return ErrTransform
	}
	if _, err := os.Stat(dataset); err != nil {
		return ErrTransform
	}
	args := []string{
		"-if", driver, "-f", "GeoJSONSeq", "-lco", "RS=NO", "-t_srs", "EPSG:4326",
		"/vsistdout/", dataset,
	}
	if layer != "" {
		args = append(args, layer)
	}
	command := exec.CommandContext(ctx, binary, args...)
	command.Env = []string{"PROJ_NETWORK=OFF", "GDAL_PAM_ENABLED=NO", "LC_ALL=C"}
	command.Dir = filepath.Dir(dataset)
	if driver == "GML" {
		command.Env = append(command.Env, "GML_EXPOSE_GML_ID=YES")
	}
	if driver == "OSM" {
		configuration, err := os.CreateTemp(command.Dir, ".atlas-osm-")
		if err != nil {
			return ErrTransform
		}
		defer func() { _ = os.Remove(configuration.Name()) }()
		_, err = configuration.Write(osmConfig)
		closeErr := configuration.Close()
		if err != nil || closeErr != nil {
			return ErrTransform
		}
		command.Env = append(command.Env, "OSM_CONFIG_FILE="+configuration.Name())
	}
	command.WaitDelay = 2 * time.Second
	bounded := &boundedWriter{output: output, remaining: limit}
	command.Stdout = bounded
	command.Stderr = io.Discard
	err := command.Run()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case bounded.overflow:
		return ErrTransformSize
	case err != nil:
		return ErrTransform
	default:
		return nil
	}
}

type boundedWriter struct {
	output    io.Writer
	remaining int64
	overflow  bool
}

func (w *boundedWriter) Write(data []byte) (int, error) {
	if int64(len(data)) > w.remaining {
		w.overflow = true
		return 0, ErrTransformSize
	}
	n, err := w.output.Write(data)
	w.remaining -= int64(n)
	return n, err
}
