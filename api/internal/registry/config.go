package registry

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/geography"
)

type Adapter string

const (
	DirectHTTP Adapter = "http"
	ArcGIS     Adapter = "arcgis"
	WFS        Adapter = "wfs"
	GoAnywhere Adapter = "goanywhere"
)

type Retrieval struct {
	Adapter       Adapter `json:"adapter"`
	Endpoint      string  `json:"endpoint"`
	Format        string  `json:"format"`
	ArchiveMember string  `json:"archive_member,omitempty"`
	Layer         string  `json:"layer,omitempty"`
	PageSize      int     `json:"page_size,omitempty"`
	SortField     string  `json:"sort_field,omitempty"`
}

type Config struct {
	Retrieval
	Keep         map[string][]string `json:"keep,omitempty"`
	ClipToState  bool                `json:"clip_to_state,omitempty"`
	FieldMapping map[string]string   `json:"field_mapping,omitempty"`
	Heavy        bool                `json:"heavy,omitempty"`
	License      string              `json:"license,omitempty"`
	Attribution  string              `json:"attribution,omitempty"`
}

var (
	shareToken = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)
	countyCode = regexp.MustCompile(`^[0-9]{3}$`)
	fieldName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z_0-9]{0,62}$`)
	hostname   = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)+$`)
)

func (c Config) Validate() error {
	return c.validate(false)
}

func (c Config) validate(detectFormat bool) error {
	switch c.Adapter {
	case DirectHTTP, GoAnywhere:
		switch c.Format {
		case "":
			if !detectFormat {
				return errors.New("unsupported file format")
			}
		case "ESRI Shapefile", "GPKG", "OpenFileGDB", "OSM", "GeoJSON", "FlatGeobuf":
		default:
			return errors.New("unsupported file format")
		}
	case ArcGIS:
		if c.Format != "ESRIJSON" && c.Format != "GeoJSON" {
			return errors.New("ArcGIS requires ESRIJSON or GeoJSON")
		}
	case WFS:
		if c.Format != "WFS" || c.Layer == "" {
			return errors.New("WFS requires the WFS format and an exact layer name")
		}
	default:
		return errors.New("unsupported retrieval adapter")
	}
	if c.PageSize != 0 || c.SortField != "" {
		if c.Adapter != ArcGIS || c.PageSize < 1 || c.PageSize > 10000 || !fieldName.MatchString(c.SortField) {
			return errors.New("ArcGIS pagination requires a bounded page size and a field to order by")
		}
	}
	if c.Adapter == GoAnywhere && c.ArchiveMember == "" {
		return errors.New("managed shares require an archive member")
	}
	if len(c.Endpoint) > 16384 || len(c.Layer) > 512 || len(c.ArchiveMember) > 512 ||
		strings.ContainsFunc(c.Layer, unicode.IsControl) || strings.ContainsFunc(c.ArchiveMember, unicode.IsControl) {
		return errors.New("invalid source endpoint, member or layer length")
	}
	if strings.ContainsAny(c.ArchiveMember, "/\\:") || c.ArchiveMember == "." || c.ArchiveMember == ".." {
		return errors.New("archive member must be a filename")
	}
	mapped := make(map[string]bool, len(c.FieldMapping))
	for input, output := range c.FieldMapping {
		key := strings.ToLower(input)
		if mapped[key] {
			return errors.New("duplicate field mapping after case normalization")
		}
		mapped[key] = true
		if !fieldName.MatchString(input) || !fieldName.MatchString(output) {
			return errors.New("field mappings require valid column names")
		}
	}
	for key, values := range c.Keep {
		if !fieldName.MatchString(key) || len(values) == 0 {
			return errors.New("attribute filters require a field and at least one value")
		}
	}
	return c.validateTemplates()
}

func (c Config) RequiresCounty() bool {
	for _, value := range []string{c.Endpoint, c.ArchiveMember, c.Layer} {
		if strings.Contains(value, "{county}") {
			return true
		}
	}
	for _, values := range c.Keep {
		for _, value := range values {
			if strings.Contains(value, "{county}") {
				return true
			}
		}
	}
	return false
}

func ValidArcGISPath(path string) bool {
	return strings.HasSuffix(strings.TrimRight(path, "/"), "/query")
}

// ArcGISQuery canonicalizes the supported source options before pagination.
// Selection, geometry encoding and batching must not be silently overridden.
func ArcGISQuery(raw string) (url.Values, error) {
	query, err := url.ParseQuery(raw)
	if err != nil {
		return nil, errors.New("invalid ArcGIS query parameters")
	}
	result := make(url.Values, len(query))
	for key, values := range query {
		canonical := strings.ToLower(key)
		switch canonical {
		case "where", "f":
		case "outfields":
			canonical = "outFields"
		case "resultrecordcount":
			canonical = "resultRecordCount"
		case "orderbyfields":
			canonical = "orderByFields"
		default:
			return nil, errors.New("unsupported ArcGIS query parameter")
		}
		if len(values) != 1 || result.Has(canonical) {
			return nil, errors.New("ambiguous ArcGIS query parameter")
		}
		result[canonical] = values
	}
	return result, nil
}

func (c Config) validateTemplates() error {
	authority, _, _ := strings.Cut(strings.TrimPrefix(c.Endpoint, "https://"), "/")
	authority, _, _ = strings.Cut(authority, "?")
	if strings.ContainsAny(authority, "{}") {
		return errors.New("endpoint templates must not appear in the hostname")
	}
	county := ""
	if c.Adapter == GoAnywhere {
		county = "201"
	}
	fixture, err := c.resolve("TX", "48", county)
	if err != nil {
		return err
	}
	u, err := url.Parse(fixture.Endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" ||
		(u.Port() != "" && u.Port() != "443") || !hostname.MatchString(u.Hostname()) {
		return errors.New("endpoint must use HTTPS and an uncredentialed provider hostname")
	}
	if _, err := netip.ParseAddr(u.Hostname()); err == nil {
		return errors.New("endpoint must use a provider hostname")
	}
	if c.Adapter == ArcGIS && !ValidArcGISPath(u.Path) {
		return errors.New("ArcGIS endpoint must end in /query")
	}
	if c.Adapter == ArcGIS {
		_, err := ArcGISQuery(u.RawQuery)
		return err
	}
	parameters, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return errors.New("invalid endpoint query")
	}
	for key := range parameters {
		switch strings.ToLower(key) {
		case "where", "outfields", "f", "orderbyfields", "resultrecordcount",
			"service", "version", "request", "typename", "typenames", "outputformat":
		default:
			return errors.New("endpoint query parameter is not supported")
		}
	}
	return nil
}

// ValidShareCounty accepts a single provider file token, never a path.
func ValidShareCounty(token string) bool { return shareToken.MatchString(token) }

func (c Config) Resolve(state, county string) (Config, error) {
	s, ok := geography.Lookup(state)
	if !ok {
		return Config{}, errors.New("unknown state")
	}
	validCounty := countyCode.MatchString
	if c.Adapter == GoAnywhere {
		validCounty = ValidShareCounty
	}
	if county != "" && !validCounty(county) {
		return Config{}, errors.New("invalid county token")
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c.resolve(s.Code, s.FIPS, county)
}

func (c Config) resolve(state, fips, county string) (Config, error) {
	values := strings.NewReplacer("{state}", state, "{fips}", fips)
	resolveValue := func(value string) (string, error) {
		value = values.Replace(value)
		if county != "" {
			value = strings.ReplaceAll(value, "{county}", county)
		}
		if strings.ContainsAny(value, "{}") {
			return "", errors.New("unknown or unresolved source template")
		}
		return value, nil
	}
	resolved := c
	var err error
	if resolved.Endpoint, err = resolveValue(c.Endpoint); err != nil {
		return Config{}, err
	}
	if resolved.ArchiveMember, err = resolveValue(c.ArchiveMember); err != nil {
		return Config{}, err
	}
	if resolved.Layer, err = resolveValue(c.Layer); err != nil {
		return Config{}, err
	}
	if c.Keep != nil {
		resolved.Keep = make(map[string][]string, len(c.Keep))
		for key, options := range c.Keep {
			for _, option := range options {
				value, err := resolveValue(option)
				if err != nil {
					return Config{}, err
				}
				resolved.Keep[key] = append(resolved.Keep[key], value)
			}
		}
	}
	return resolved, nil
}

func (c Config) Fingerprint() ([sha256.Size]byte, error) {
	if err := c.Validate(); err != nil {
		return [sha256.Size]byte{}, err
	}
	bytes, err := json.Marshal(struct {
		Retrieval
		Keep         map[string][]string `json:"keep,omitempty"`
		ClipToState  bool                `json:"clip_to_state,omitempty"`
		FieldMapping map[string]string   `json:"field_mapping,omitempty"`
	}{Retrieval: c.Retrieval, Keep: c.Keep, ClipToState: c.ClipToState, FieldMapping: c.FieldMapping})
	if err != nil {
		return [sha256.Size]byte{}, fmt.Errorf("encode retrieval fingerprint: %w", err)
	}
	return sha256.Sum256(bytes), nil
}

// FederalClip fixes the clipping policy for federal data. The outline
// defines the mask, so a refresh must never intersect it with the old mask.
func FederalClip(layer string) bool {
	return layer != "boundaries.states"
}
