package registry

import (
	"errors"
	"strings"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/geography"
)

// InspectionConfig applies catalog rules without requiring the file driver
// that this operation is intended to discover.
func (source LegacySource) InspectionConfig() (Config, string, error) {
	if source.State == nil {
		return Config{}, "", ErrSourceConfiguration
	}
	entry, err := source.prepareSource(true)
	if err != nil {
		return Config{}, "", ErrSourceConfiguration
	}
	if _, err := entry.config.ResolveInspection(*source.State); err != nil {
		return Config{}, "", ErrSourceConfiguration
	}
	return entry.config, entry.host, nil
}

// ResolveInspection leaves a share's county placeholder for matching against the
// provider listing. Draft files can omit the format until GDAL identifies it.
func (c Config) ResolveInspection(state string) (Config, error) {
	if err := c.validate(true); err != nil {
		return Config{}, err
	}
	s, ok := geography.Lookup(state)
	if !ok {
		return Config{}, errors.New("unknown state")
	}
	var member string
	if c.Adapter == GoAnywhere {
		if strings.Count(c.ArchiveMember, "{county}") > 1 {
			return Config{}, errors.New("multiple county placeholders in share name")
		}
		member = strings.NewReplacer("{state}", s.Code, "{fips}", s.FIPS).Replace(c.ArchiveMember)
		// County-specific layers and filters apply only after listing files.
		c.ArchiveMember, c.Layer, c.Keep = "", "", nil
	}
	resolved, err := c.resolve(s.Code, s.FIPS, "")
	if err != nil {
		return Config{}, err
	}
	if c.Adapter == GoAnywhere {
		resolved.ArchiveMember = member
	}

	return resolved, nil
}
