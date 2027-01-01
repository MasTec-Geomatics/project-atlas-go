package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/geography"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
)

func isSolarArchive(c registry.Config) bool {
	return c.Adapter == registry.DirectHTTP && c.Format == "ESRI Shapefile" && c.Layer == "" && c.ArchiveMember == "" && c.Endpoint == "https://energy.usgs.gov/uspvdb/assets/data/uspvdbSHP.zip"
}

// Require every other jurisdiction in the complete national file. A truncated
// file, unknown state code or second missing jurisdiction needs investigation.
func solarStateAbsent(ctx context.Context, r io.Reader, state string) bool {
	if _, ok := geography.Lookup(state); !ok {
		return false
	}
	seen := make(map[string]bool)
	decoder := json.NewDecoder(r)
	for ctx.Err() == nil {
		var row struct {
			Properties struct {
				State string `json:"p_state"`
			} `json:"properties"`
		}
		err := decoder.Decode(&row)
		if errors.Is(err, io.EOF) {
			return len(seen) == len(geography.States())-1
		}
		code := row.Properties.State
		if _, ok := geography.Lookup(code); err != nil || !ok || code == state {
			return false
		}
		seen[code] = true
	}
	return false
}
