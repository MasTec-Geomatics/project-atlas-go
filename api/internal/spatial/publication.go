package spatial

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/geography"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/spatial/spatialdb"
	"github.com/jackc/pgx/v5"
)

// ErrOutsideCoverage indicates valid federal features were all removed by the exact state clip.
var ErrOutsideCoverage = errors.New("no overlap with state outline")

func PublishState(ctx context.Context, tx pgx.Tx, executionID int64, attempt int32) error {
	q := spatialdb.New(tx)
	target, err := q.PublicationTarget(ctx, spatialdb.PublicationTargetParams{ID: executionID, OwnerAttempt: attempt})
	if err != nil {
		return err
	}
	layer := target.PublicationSchema + "." + target.PublicationTable
	if !registry.ValidLayer(layer) {
		return ErrValidation
	}
	if _, ok := geography.Lookup(target.State); !ok {
		return ErrValidation
	}
	// Serialize schema changes across different states of the same layer. The lock
	// key matches the inherited publisher during the migration rehearsal.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", target.PublicationSchema+"."+target.PublicationTable); err != nil {
		return err
	}
	// ADR 0017 selects one coverage set. Use the pinned revisions even
	// when a state request fell back to federal sources or the catalog changed.
	var clipOverride *bool
	if target.Federal {
		clipOverride = new(registry.FederalClip(layer))
	}
	if err := prepareCandidate(ctx, tx, executionID, attempt, target.State, clipOverride); err != nil {
		if errors.Is(err, ErrOutsideCoverage) {
			if cleanupErr := q.ClearStagedExecution(ctx, spatialdb.ClearStagedExecutionParams{ExecutionID: executionID, Attempt: attempt}); cleanupErr != nil {
				return cleanupErr
			}
		}
		return err
	}
	table := pgx.Identifier{target.PublicationSchema, target.PublicationTable}.Sanitize()
	createTable := "CREATE TABLE " + table + ` (
		id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		state text NOT NULL,
		geom geometry(Geometry, 4326)
	)`
	if err := ensureRelation(ctx, tx, target.ID, target.PublicationTable, table, createTable, ""); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "CREATE INDEX IF NOT EXISTS "+indexName(target.PublicationTable, "_state_idx")+" ON "+table+" (state)"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "CREATE INDEX IF NOT EXISTS "+indexName(target.PublicationTable, "_geom_idx")+" ON "+table+" USING gist (geom)"); err != nil {
		return err
	}

	if target.PublicationSchema == "boundaries" && target.PublicationTable == "states" {
		var invalid bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_temp.atlas_candidate WHERE ST_Dimension(geom) <> 2)").Scan(&invalid); err != nil {
			return err
		}
		if invalid {
			return ErrValidation
		}
	}
	attributes, err := addAttributes(ctx, tx, table)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE state = $1", target.State); err != nil {
		return err
	}
	columns := append([]string{"state", "geom"}, attributes...)
	projection := []string{"$1", "c.geom"}
	for _, attribute := range attributes {
		projection = append(projection, "v."+attribute)
	}
	insert := "INSERT INTO " + table + " (" + strings.Join(columns, ", ") + ") SELECT " +
		strings.Join(projection, ", ") + " FROM pg_temp.atlas_candidate c " +
		"CROSS JOIN LATERAL jsonb_populate_record(NULL::" + table + ", c.attributes) v"
	inserted, err := tx.Exec(ctx, insert, target.State)
	if err != nil {
		return err
	}
	if inserted.RowsAffected() < 1 {
		return ErrEmptyResult
	}
	viewName := target.PublicationTable + "_" + strings.ToLower(target.State)
	view := pgx.Identifier{target.PublicationSchema, viewName}.Sanitize()
	definition := view + " AS SELECT * FROM " + table + " WHERE state = '" + target.State + "'"
	if err := ensureRelation(ctx, tx, target.ID, viewName, view, "CREATE VIEW "+definition, "CREATE OR REPLACE VIEW "+definition); err != nil {
		return err
	}
	if err := q.InsertPublication(ctx, spatialdb.InsertPublicationParams{
		ExecutionID: executionID, DatasetID: target.ID, State: target.State, RowCount: inserted.RowsAffected(),
	}); err != nil {
		return err
	}
	return q.ClearStagedExecution(ctx, spatialdb.ClearStagedExecutionParams{ExecutionID: executionID, Attempt: attempt})
}

func prepareCandidate(ctx context.Context, tx pgx.Tx, executionID int64, attempt int32, state string, clipOverride *bool) error {
	var conflicts bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM atlas_etl.staged_features
			WHERE execution_id = $1 AND attempt = $2 AND partition_scope IS NOT NULL
			GROUP BY partition_scope, source_feature_id
			HAVING count(DISTINCT (geometry, attributes, clip_to_state)) > 1
		)
	`, executionID, attempt).Scan(&conflicts); err != nil {
		return err
	}
	if conflicts {
		return fmt.Errorf("%w: a partitioned feature changed during acquisition", ErrValidation)
	}
	// PostgreSQL utility commands cannot bind query parameters to the defining
	// SELECT. Create the temporary table first, then bind values on INSERT.
	if _, err := tx.Exec(ctx, `CREATE TEMP TABLE atlas_candidate (
		geom geometry(Geometry, 4326), attributes jsonb NOT NULL, clip_to_state boolean NOT NULL
	) ON COMMIT DROP`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO pg_temp.atlas_candidate
		SELECT ST_Force2D(ST_GeomFromGeoJSON(geometry)), attributes, COALESCE($3::boolean, clip_to_state)
		FROM (
			SELECT geometry, attributes, clip_to_state FROM atlas_etl.staged_features
			WHERE execution_id = $1 AND attempt = $2 AND partition_scope IS NULL
			UNION ALL
			SELECT DISTINCT ON (partition_scope, source_feature_id) geometry, attributes, clip_to_state
			FROM atlas_etl.staged_features
			WHERE execution_id = $1 AND attempt = $2 AND partition_scope IS NOT NULL
		) candidate
	`, executionID, attempt, clipOverride); err != nil {
		return fmt.Errorf("%w: geometry could not be read", ErrValidation)
	}
	var invalid, clip, empty bool
	if err := tx.QueryRow(ctx, `
		SELECT count(*)=0, COALESCE(bool_or(geom IS NULL OR ST_IsEmpty(geom) OR NOT ST_IsValid(geom)), true),
		       COALESCE(bool_or(clip_to_state), false)
		FROM pg_temp.atlas_candidate
	`).Scan(&empty, &invalid, &clip); err != nil {
		return err
	}
	if empty {
		return ErrEmptyResult
	}
	if invalid {
		return ErrInvalidGeometry
	}
	if !clip {
		return nil
	}
	var usable bool
	if err := tx.QueryRow(ctx, `SELECT count(*) > 0
	    AND COALESCE(bool_and(geom IS NOT NULL AND ST_Dimension(geom)=2 AND ST_IsValid(geom) AND NOT ST_IsEmpty(geom)), false)
	    FROM boundaries.states WHERE state = $1`, state).Scan(&usable); err != nil {
		return err
	}
	if !usable {
		return ErrMissingOutline
	}
	if _, err := tx.Exec(ctx, `
		WITH boundary AS (SELECT ST_Union(geom) AS geom FROM boundaries.states WHERE state = $1)
		UPDATE pg_temp.atlas_candidate c
		SET geom = ST_Multi(ST_CollectionExtract(ST_Intersection(c.geom, b.geom), ST_Dimension(c.geom) + 1))
		FROM boundary b WHERE c.clip_to_state
	`, state); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM pg_temp.atlas_candidate WHERE ST_IsEmpty(geom)"); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `
		SELECT count(*)=0, COALESCE(bool_or(geom IS NULL OR NOT ST_IsValid(geom)), true)
		FROM pg_temp.atlas_candidate
	`).Scan(&empty, &invalid); err != nil {
		return err
	}
	if empty {
		if clipOverride != nil && *clipOverride {
			return ErrOutsideCoverage
		}
		return ErrEmptyResult
	}
	if invalid {
		return ErrInvalidGeometry
	}
	return nil
}

func addAttributes(ctx context.Context, tx pgx.Tx, table string) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT key, COALESCE(
			CASE WHEN count(DISTINCT t) = 1 THEN min(t) END,
			CASE WHEN count(t) = 0 THEN 'null' ELSE 'mixed' END
		)
		FROM pg_temp.atlas_candidate c
		CROSS JOIN LATERAL jsonb_each(c.attributes) a
		CROSS JOIN LATERAL (SELECT nullif(jsonb_typeof(a.value), 'null') AS t) AS kinds
		GROUP BY key ORDER BY key LIMIT 513
	`)
	if err != nil {
		return nil, err
	}
	type column struct{ Name, Kind string }
	columns, err := pgx.CollectRows(rows, pgx.RowToStructByPos[column])
	if err != nil {
		return nil, err
	}
	if len(columns) > 512 {
		return nil, ErrValidation
	}
	// Never alter a published column type implicitly. Null values impose no
	// type requirement and an existing jsonb column accepts any JSON kind.
	var existing map[string]string
	if err := tx.QueryRow(ctx, `
		SELECT coalesce(jsonb_object_agg(attname, atttypid::regtype::text),'{}'::jsonb)
		FROM pg_catalog.pg_attribute WHERE attrelid=$1::text::regclass
		  AND attnum>0 AND NOT attisdropped
	`, table).Scan(&existing); err != nil {
		return nil, err
	}
	types := map[string]string{"number": "numeric", "string": "text", "boolean": "boolean", "array": "jsonb", "object": "jsonb", "mixed": "jsonb"}
	quoted := make([]string, 0, len(columns))
	for _, column := range columns {
		if !columnIdentifier.MatchString(column.Name) || slices.Contains([]string{"id", "state", "geom"}, column.Name) {
			return nil, ErrValidation
		}
		identifier := pgx.Identifier{column.Name}.Sanitize()
		incoming := types[column.Kind]
		if current, ok := existing[column.Name]; ok {
			if current != incoming && current != "jsonb" && column.Kind != "null" && !compatibleAttribute(current, incoming) {
				return nil, fmt.Errorf("%w: field %s has type %s, received %s", ErrValidation, column.Name, current, incoming)
			}
		} else if column.Kind == "null" {
			continue
		} else if _, err := tx.Exec(ctx, "ALTER TABLE "+table+" ADD COLUMN "+identifier+" "+incoming); err != nil {
			return nil, err
		}
		quoted = append(quoted, identifier)
	}
	return quoted, nil
}

func indexName(table, suffix string) string {
	name := table + suffix
	if len(name) > 63 {
		hash := sha256.Sum256([]byte(name))
		name = table[:40] + "_" + hex.EncodeToString(hash[:5]) + suffix
	}
	return pgx.Identifier{name}.Sanitize()
}

func compatibleAttribute(current, incoming string) bool {
	switch incoming {
	case "text":
		return current == "character varying" || current == "character"
	case "numeric":
		return slices.Contains([]string{"smallint", "integer", "bigint", "real", "double precision"}, current)
	}
	return false
}

// Only a successful CREATE grants automatic adoption. Existing objects must
// match the approved identity again after locking out concurrent DDL.
func ensureRelation(ctx context.Context, tx pgx.Tx, datasetID int64, name, qualified, create, replace string) error {
	q := spatialdb.New(tx)
	params := spatialdb.PublicationRelationParams{DatasetID: datasetID, RelationName: name, Qualified: qualified}
	relation, err := q.PublicationRelation(ctx, params)
	if err != nil {
		return err
	}
	if !relation.Present {
		if relation.Registered {
			return fmt.Errorf("%w: missing approved publication relation requires reconciliation", ErrValidation)
		}
		if _, err := tx.Exec(ctx, create); err != nil {
			return err
		}
		return q.RecordCreatedRelation(ctx, spatialdb.RecordCreatedRelationParams(params))
	}
	if !relation.Approved {
		return fmt.Errorf("%w: unapproved publication relation", ErrValidation)
	}
	if _, err := tx.Exec(ctx, "LOCK TABLE "+qualified+" IN ACCESS SHARE MODE"); err != nil {
		return err
	}
	locked, err := q.PublicationRelation(ctx, params)
	if err != nil {
		return err
	}
	if !locked.Approved {
		return fmt.Errorf("%w: publication relation changed", ErrValidation)
	}
	if replace != "" && locked.Expandable {
		_, err = tx.Exec(ctx, replace)
	}
	return err
}
