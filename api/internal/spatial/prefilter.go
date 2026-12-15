package spatial

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// A transformed geographic rectangle can cut through a curved edge in a
// projected CRS. Only use this optimization when GDAL confirms a single
// geometry field with axis-aligned longitude and latitude. If discovery fails,
// leave all features for the existing PostGIS intersection.
func safeExtentFilter(ctx context.Context, binary, dataset, driver, layer string, extent Extent) bool {
	switch driver {
	case "ESRI Shapefile", "GPKG", "OpenFileGDB", "GeoJSON", "FlatGeobuf":
	default:
		return false
	}
	// A spatial predicate drops null geometries before the staging validator
	// sees them. Require a zero count, otherwise let staging see the full input.
	// A collection can contain EMPTY before its closing parentheses.
	predicate := "OGR_GEOMETRY IS NULL OR OGR_GEOM_WKT LIKE '%EMPTY%'"
	if driver == "GPKG" {
		// GeoPackage evaluates -where in SQLite, without OGR virtual fields.
		// Identify the geometry column before using a native emptiness check.
		var info struct {
			Layers []struct{ GeometryFields []struct{ Name string } }
		}
		if json.Unmarshal(extentMetadata(ctx, binary, dataset, driver, layer, ""), &info) != nil || len(info.Layers) != 1 || len(info.Layers[0].GeometryFields) != 1 {
			return false
		}
		name := info.Layers[0].GeometryFields[0].Name
		if !geometryColumn.MatchString(name) {
			return false
		}
		column := `"` + name + `"`
		predicate = column + " IS NULL OR ST_IsEmpty(" + column + ")"
	}
	return axisAlignedCRS(extentMetadata(ctx, binary, dataset, driver, layer, predicate), driver, layer, extent)
}

var geometryColumn = regexp.MustCompile(`^[A-Za-z_][A-Za-z_0-9]{0,127}$`)

// Excluded river polygons can exceed the per-feature staging budget. Push
// down only simple text selections confirmed by the GeoPackage schema.
// Stage still applies the original filter and validates every retained row.
var filterLabel = regexp.MustCompile(`^[a-zA-Z0-9 /_-]{1,128}$`)

func textPrefilter(data []byte, layer string, keep map[string][]string) string {
	var info struct {
		DriverShortName string
		Layers          []struct {
			Name   string
			Fields []struct{ Name, Type, SubType string }
		}
	}
	if json.Unmarshal(data, &info) != nil || info.DriverShortName != "GPKG" ||
		len(info.Layers) != 1 || !strings.EqualFold(info.Layers[0].Name, layer) {
		return ""
	}
	for _, field := range info.Layers[0].Fields {
		values := keep[field.Name]
		if len(values) == 0 || len(values) > 64 || field.Type != "String" || field.SubType != "" || !geometryColumn.MatchString(field.Name) {
			continue
		}
		for _, value := range values {
			if !filterLabel.MatchString(value) {
				return ""
			}
		}
		// SQLite compares embedded NULs literally but GDAL can truncate them.
		// Leave ambiguous values to the existing Go filter.
		column := `"` + field.Name + `"`
		return column + ` IN ('` + strings.Join(values, "','") + `') OR typeof(` + column + `) <> 'text' OR instr(` + column + `, char(0)) > 0`
	}
	return ""
}

func extentMetadata(ctx context.Context, binary, dataset, driver, layer, predicate string) []byte {
	args := []string{"-ro", "-json", "-al", "-so", "-nomd", "-noextent", "-if", driver}
	if predicate == "" {
		args = append(args, "-nocount")
	} else {
		args = append(args, "-where", predicate)
	}
	args = append(args, dataset)
	if layer != "" {
		args = append(args, layer)
	}
	cmd := exec.CommandContext(ctx, filepath.Join(filepath.Dir(binary), "ogrinfo"), args...)
	cmd.Env = offlineGDALEnv()
	cmd.Dir = filepath.Dir(dataset)
	cmd.WaitDelay = 2 * time.Second
	var metadata bytes.Buffer
	cmd.Stdout = &boundedWriter{output: &metadata, remaining: 2 << 20}
	if err := cmd.Run(); err != nil {
		return nil
	}
	return metadata.Bytes()
}

func axisAlignedCRS(data []byte, driver, layer string, extent Extent) bool {
	var info struct {
		DriverShortName string
		Layers          []struct {
			Name           string
			FeatureCount   *int64
			Fields         []struct{ Name string }
			GeometryFields []struct {
				CoordinateSystem struct {
					DataAxisToSRSAxisMapping []int
					ProjJSON                 struct {
						ID struct {
							Authority string
							Code      int
						}
					}
				}
			}
		}
	}
	if json.Unmarshal(data, &info) != nil || info.DriverShortName != driver || len(info.Layers) != 1 {
		return false
	}
	selected := info.Layers[0]
	if selected.FeatureCount == nil || *selected.FeatureCount != 0 {
		return false
	}
	for _, field := range selected.Fields {
		if strings.EqualFold(field.Name, "OGR_GEOMETRY") || strings.EqualFold(field.Name, "OGR_GEOM_WKT") {
			return false
		}
	}
	if (layer != "" && selected.Name != layer) || len(selected.GeometryFields) != 1 {
		return false
	}
	crs := selected.GeometryFields[0].CoordinateSystem
	id := crs.ProjJSON.ID
	if id.Authority != "EPSG" {
		return false
	}
	switch id.Code {
	case 4326:
		return slices.Equal(crs.DataAxisToSRSAxisMapping, []int{2, 1})
	case 3857:
		// Keep the entire rectangle within the usable Web Mercator domain.
		return extent[1] >= -85 && extent[3] <= 85 && slices.Equal(crs.DataAxisToSRSAxisMapping, []int{1, 2})
	default:
		return false
	}
}
