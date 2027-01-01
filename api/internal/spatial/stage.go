package spatial

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/spatial/spatialdb"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrStage           = errors.New("invalid spatial staging input")
	ErrValidation      = errors.New("publication candidate did not pass validation")
	ErrMissingField    = fmt.Errorf("%w: filter field missing", ErrStage)
	ErrFieldConflict   = fmt.Errorf("%w: conflicting or incompatible field", ErrStage)
	ErrFeatureSize     = fmt.Errorf("%w: transformed feature exceeds staging limit", ErrStage)
	ErrMissingGeometry = fmt.Errorf("%w: feature has no geometry", ErrValidation)
	ErrMissingOutline  = fmt.Errorf("%w: missing usable state outline", ErrValidation)
	ErrInvalidGeometry = fmt.Errorf("%w: invalid or empty geometry", ErrValidation)
	ErrEmptyResult     = fmt.Errorf("%w: no publishable features", ErrValidation)
)

var columnIdentifier = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

type StageOptions struct {
	ExecutionID    int64
	Attempt        int32
	SourceOrdinal  int32
	ClipToState    bool
	Keep           map[string][]string
	FieldMapping   map[string]string
	PartitionScope int64
	LargeFeatures  bool
	SoilPolygons   bool
}

func featureScanner(r io.Reader, large bool) *bufio.Scanner {
	limit := 16 << 20
	if large {
		limit = 64 << 20
	}
	line := bufio.NewScanner(r)
	line.Buffer(make([]byte, 64<<10), limit)
	return line
}

func Stage(ctx context.Context, pool *pgxpool.Pool, transformed io.Reader, options StageOptions) (int64, error) {
	if options.ExecutionID < 1 || options.Attempt < 1 || options.SourceOrdinal < 1 {
		return 0, ErrStage
	}

	mapping := make(map[string]string, len(options.FieldMapping))
	for key, value := range options.FieldMapping {
		key = strings.ToLower(key)
		if _, ok := mapping[key]; ok {
			return 0, ErrFieldConflict
		}
		mapping[key] = strings.ToLower(value)
	}
	options.FieldMapping = mapping
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := spatialdb.New(tx)
	if err := q.ClearStagedSource(ctx, spatialdb.ClearStagedSourceParams{
		ExecutionID: options.ExecutionID, Attempt: options.Attempt, SourceOrdinal: options.SourceOrdinal,
	}); err != nil {
		return 0, err
	}
	line := featureScanner(cancelReader{ctx: ctx, Reader: transformed}, options.LargeFeatures)
	rows := make([]spatialdb.CopyStagedFeaturesParams, 0, 256)
	// Limit retained data as well as row count. A single complex polygon
	// can approach the per-feature cap, even when the batch is nearly empty.
	const batchBytes = 4 << 20
	var pending int
	var total int64
	for line.Scan() {
		if len(bytes.TrimSpace(line.Bytes())) == 0 {
			continue
		}
		row, kept, err := stageFeature(line.Bytes(), options)
		if err != nil {
			return 0, err
		}
		if !kept {
			continue
		}
		rows = append(rows, row)
		pending += len(row.Geometry) + len(row.Attributes)
		if len(rows) == cap(rows) || pending >= batchBytes {
			copied, err := q.CopyStagedFeatures(ctx, rows)
			if err != nil {
				return 0, err
			}
			total += copied
			clear(rows)
			pending = 0
			rows = rows[:0]
		}
	}
	if errors.Is(line.Err(), bufio.ErrTooLong) {
		return 0, ErrFeatureSize
	}
	if err := line.Err(); err != nil {
		return 0, fmt.Errorf("read transformed features: %w", err)
	}
	if len(rows) > 0 {
		copied, err := q.CopyStagedFeatures(ctx, rows)
		if err != nil {
			return 0, err
		}
		total += copied
	}
	// Fence immediately before commit. Do not block cancellation while GDAL
	// output is being read. A superseded writer must roll all its rows back.
	if _, err := q.LockStagingOwner(ctx, spatialdb.LockStagingOwnerParams{ID: options.ExecutionID, OwnerAttempt: options.Attempt}); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return total, nil
}

func stageFeature(data []byte, options StageOptions) (spatialdb.CopyStagedFeaturesParams, bool, error) {
	var feature struct {
		Type       string                     `json:"type"`
		Geometry   json.RawMessage            `json:"geometry"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(data, &feature); err != nil || feature.Type != "Feature" {
		return spatialdb.CopyStagedFeaturesParams{}, false, ErrStage
	}
	byName := make(map[string]json.RawMessage, len(feature.Properties))
	for name, value := range feature.Properties {
		key := strings.ToLower(name)
		if _, exists := byName[key]; exists {
			return spatialdb.CopyStagedFeaturesParams{}, false, ErrFieldConflict
		}
		byName[key] = value
	}
	for field, accepted := range options.Keep {
		raw, exists := byName[strings.ToLower(field)]
		if !exists {
			return spatialdb.CopyStagedFeaturesParams{}, false, ErrMissingField
		}
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			value = string(raw)
		}
		if !slices.Contains(accepted, value) {
			return spatialdb.CopyStagedFeaturesParams{}, false, nil
		}
	}
	properties := make(map[string]json.RawMessage, len(byName))
	for name, value := range byName {
		if name == "ogc_fid" {
			continue
		}
		if mapped, exists := options.FieldMapping[name]; exists {
			name = mapped
		}
		switch name {
		case "id", "state", "geom":
			name = "source_" + name
		}
		if _, exists := properties[name]; exists || !columnIdentifier.MatchString(name) {
			return spatialdb.CopyStagedFeaturesParams{}, false, ErrFieldConflict
		}
		properties[name] = value
	}
	if len(feature.Geometry) == 0 || string(feature.Geometry) == "null" {
		return spatialdb.CopyStagedFeaturesParams{}, false, ErrMissingGeometry
	}
	values, err := json.Marshal(properties)
	if err != nil {
		return spatialdb.CopyStagedFeaturesParams{}, false, ErrStage
	}
	var partition pgtype.Int8
	var featureID pgtype.Text
	if options.PartitionScope > 0 {
		var id string
		if err := json.Unmarshal(byName["gml_id"], &id); err != nil || id == "" || len(id) > 1024 {
			return spatialdb.CopyStagedFeaturesParams{}, false, ErrValidation
		}
		if options.SoilPolygons {
			var key json.Number
			if err := json.Unmarshal(byName["mupolygonkey"], &key); err != nil {
				return spatialdb.CopyStagedFeaturesParams{}, false, ErrValidation
			}
			n, err := key.Int64()
			if err != nil || n <= 0 {
				return spatialdb.CopyStagedFeaturesParams{}, false, ErrValidation
			}
			id = key.String()
		}
		partition = pgtype.Int8{Int64: options.PartitionScope, Valid: true}
		featureID = pgtype.Text{String: id, Valid: true}
	}
	return spatialdb.CopyStagedFeaturesParams{
		ExecutionID: options.ExecutionID, Attempt: options.Attempt, SourceOrdinal: options.SourceOrdinal,
		ClipToState: options.ClipToState, Geometry: feature.Geometry, Attributes: values,
		PartitionScope: partition, SourceFeatureID: featureID,
	}, true, nil
}
