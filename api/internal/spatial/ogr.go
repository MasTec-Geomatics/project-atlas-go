package spatial

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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
	return TransformInExtent(ctx, binary, dataset, driver, layer, limit, output, nil, nil)
}

// TransformInExtent limits GDAL input in the layer's own CRS using an optional WGS84 extent.
func TransformInExtent(ctx context.Context, binary, dataset, driver, layer string, limit int64, output io.Writer, extent *Extent, keep map[string][]string) error {
	return transformInExtent(ctx, binary, dataset, driver, layer, limit, output, extent, keep, transformOptions{})
}

// TransformGML optionally honors EPSG axis order even for abbreviated CRS names.
// Shorthand WFS 1.1 GML3 encodes EPSG:4326 positions latitude first.
func TransformGML(ctx context.Context, binary, dataset string, limit int64, output io.Writer, authority, repair bool) error {
	return transformInExtent(ctx, binary, dataset, "GML", "", limit, output, nil, nil, transformOptions{authorityGML: authority, makeValid: repair})
}

type transformOptions struct {
	authorityGML bool
	makeValid    bool
}

// TransformSolarArchive reads the complete national shapefile without a spatial prefilter.
func TransformSolarArchive(ctx context.Context, binary, dataset string, limit int64, output io.Writer, repair bool) error {
	return transformInExtent(ctx, binary, dataset, "ESRI Shapefile", "", limit, output, nil, nil, transformOptions{makeValid: repair})
}

// TransformArcGISValid repairs invalid geometries before the normal publication checks.
// Only use this for sources with an explicit repair policy.
func TransformArcGISValid(ctx context.Context, binary, dataset string, limit int64, output io.Writer, extent *Extent) error {
	return transformInExtent(ctx, binary, dataset, "ESRIJSON", "", limit, output, extent, nil, transformOptions{makeValid: true})
}

func transformInExtent(ctx context.Context, binary, dataset, driver, layer string, limit int64, output io.Writer, extent *Extent, keep map[string][]string, options transformOptions) error {
	drivers := []string{"ESRI Shapefile", "GPKG", "OpenFileGDB", "OSM", "GeoJSON", "FlatGeobuf", "ESRIJSON", "GML"}
	if !filepath.IsAbs(binary) || !filepath.IsAbs(dataset) || !slices.Contains(drivers, driver) ||
		strings.HasPrefix(layer, "-") || strings.ContainsFunc(layer, unicode.IsControl) || limit <= 0 {
		return ErrTransform
	}
	if _, err := os.Stat(dataset); err != nil {
		return fmt.Errorf("%w: stat dataset: %w", ErrTransform, err)
	}
	// The GeoJSONSeq default of seven decimals collapses narrow polygon
	// rings before PostGIS can validate them. Match the published XY schema.
	args := []string{
		"-if", driver, "-f", "GeoJSONSeq", "-lco", "RS=NO", "-lco", "COORDINATE_PRECISION=15", "-dim", "XY", "-t_srs", "EPSG:4326",
	}
	if options.makeValid {
		args = append(args, "-makevalid")
	}
	if options.authorityGML {
		args = append(args, "-oo", "CONSIDER_EPSG_AS_URN=YES")
	}
	if driver == "GPKG" && layer != "" && len(keep) == 1 {
		if where := textPrefilter(extentMetadata(ctx, binary, dataset, driver, layer, ""), layer, keep); where != "" {
			args = append(args, "-where", where)
		}
	}
	if extent != nil && !extent.valid() {
		return ErrMissingOutline
	}
	filtered := extent != nil && safeExtentFilter(ctx, binary, dataset, driver, layer, *extent)
	if filtered {
		args = append(args, "-spat")
		for _, coordinate := range extent {
			args = append(args, strconv.FormatFloat(coordinate, 'f', -1, 64))
		}
		args = append(args, "-spat_srs", "EPSG:4326")
	}
	args = append(args, "/vsistdout/", dataset)
	if layer != "" {
		args = append(args, layer)
	}
	command := exec.CommandContext(ctx, binary, args...)
	command.Env = offlineGDALEnv()
	command.Dir = filepath.Dir(dataset)
	if driver == "OSM" {
		configuration, err := os.CreateTemp(command.Dir, ".atlas-osm-")
		if err != nil {
			return fmt.Errorf("%w: create OSM configuration: %w", ErrTransform, err)
		}
		defer func() { _ = os.Remove(configuration.Name()) }()
		_, err = configuration.Write(osmConfig)
		closeErr := configuration.Close()
		if err != nil || closeErr != nil {
			return fmt.Errorf("%w: write OSM configuration: %w", ErrTransform, errors.Join(err, closeErr))
		}
		command.Env = append(command.Env, "OSM_CONFIG_FILE="+configuration.Name())
	}
	command.WaitDelay = 2 * time.Second
	bounded := &boundedWriter{output: output, remaining: limit}
	command.Stdout = bounded
	var diagnostic gdalDiagnostic
	command.Stderr = &diagnostic
	err := command.Run()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case bounded.writeErr != nil:
		// Run prioritizes an unsuccessful exit over a concurrent stdout copy error.
		if errors.Is(bounded.writeErr, ErrTransformSize) {
			return ErrTransformSize
		}
		return fmt.Errorf("%w: write features: %w", ErrTransform, bounded.writeErr)
	case err != nil:
		return fmt.Errorf("%w: execute ogr2ogr%s: %w", ErrTransform, diagnostic.code(), err)
	case filtered && driver == "ESRI Shapefile" && len(keep) == 0 && bounded.remaining == limit:
		// A geographic prefilter alone cannot prove that the source is
		// nonempty. Let PostGIS verify the complete input against the
		// exact outline. A genuinely empty file still fails validation.
		return transformInExtent(ctx, binary, dataset, driver, layer, limit, output, nil, keep, options)
	default:
		return nil
	}
}

type boundedWriter struct {
	output    io.Writer
	remaining int64
	writeErr  error
}

func (w *boundedWriter) Write(data []byte) (int, error) {
	if int64(len(data)) > w.remaining {
		w.writeErr = ErrTransformSize
		return 0, ErrTransformSize
	}
	n, err := w.output.Write(data)
	w.remaining -= int64(n)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	w.writeErr = err
	return n, err
}

// Only a GDAL numeric error code can leave stderr. Provider content, paths
// and connection details in diagnostic messages are not safe to log.
type gdalDiagnostic []byte

func (d *gdalDiagnostic) Write(data []byte) (int, error) {
	*d = append(*d, data[:min(len(data), 4096-len(*d))]...)
	return len(data), nil
}

var gdalErrorCode = regexp.MustCompile("(?m)^ERROR [0-9]{1,6}:")

func (d gdalDiagnostic) code() string {
	if code := gdalErrorCode.Find(d); code != nil {
		return " (" + string(code[:len(code)-1]) + ")"
	}
	return ""
}
