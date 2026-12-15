package pipeline

import (
	"context"
	"errors"
	"path"
	"strings"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
)

var errMissingShareLayer = errors.New("missing share layer")

func (p *Pipeline) shareCounties(ctx context.Context, state string, config registry.Config, provider int64, hosts []string, spacing time.Duration) ([]string, error) {
	resolved, err := config.ResolveInspection(state)
	if err != nil {
		return nil, err
	}
	client, err := acquisition.NewHTTP(hosts, p.limits.HTTP)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	return client.WithPermit(p.ProviderPermit(provider, spacing)).ShareCounties(ctx, resolved.Endpoint, resolved.ArchiveMember)
}

// A missing optional layer is distinct from a damaged archive or ambiguous selection.
// Only a different complete shapefile set is evidence for skipping this county.
func missingShareLayer(names []string, config registry.Config) bool {
	if config.Adapter != registry.GoAnywhere || config.Format != "ESRI Shapefile" || config.Layer == "" {
		return false
	}
	files := make(map[string]bool, len(names))
	for _, name := range names {
		if strings.EqualFold(path.Base(name), config.Layer+".shp") {
			return false
		}
		files[strings.ToLower(name)] = true
	}
	for name := range files {
		if stem, ok := strings.CutSuffix(name, ".shp"); ok && files[stem+".shx"] && files[stem+".dbf"] {
			return true
		}
	}
	return false
}
