package spatial

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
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
	args := []string{"-ro", "-json", "-al", "-so", "-nomd", "-noextent", "-where", "OGR_GEOMETRY IS NULL", "-if", driver, dataset}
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
		return false
	}
	return axisAlignedCRS(metadata.Bytes(), driver, layer, extent)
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
		if strings.EqualFold(field.Name, "OGR_GEOMETRY") {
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
