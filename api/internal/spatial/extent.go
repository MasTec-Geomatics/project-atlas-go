package spatial

import (
	"context"
	"errors"
	"fmt"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/spatial/spatialdb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Extent is a coarse WGS84 filter in west, south, east, north order.
// Publication still intersects every retained feature with the exact mask.
type Extent [4]float64

func (e Extent) valid() bool {
	return e[0] >= -180 && e[1] >= -90 && e[2] <= 180 && e[3] <= 90 && e[0] < e[2] && e[1] < e[3]
}

// FederalExtent uses the pinned execution sources just like PublishState.
// A state-specific request can fall back to the federal coverage set.
func FederalExtent(ctx context.Context, db spatialdb.DBTX, executionID int64, attempt int32) (*Extent, error) {
	target, err := spatialdb.New(db).PublicationTarget(ctx, spatialdb.PublicationTargetParams{ID: executionID, OwnerAttempt: attempt})
	if err != nil {
		return nil, err
	}
	if !target.Federal || !registry.FederalClip(target.PublicationSchema+"."+target.PublicationTable) {
		return nil, nil
	}
	return stateExtent(ctx, db, target.State)
}

func stateExtent(ctx context.Context, db spatialdb.DBTX, state string) (*Extent, error) {
	// The dynamically published table may not exist before the first state load.
	var e Extent
	err := db.QueryRow(ctx, `
		WITH outline AS (
		    SELECT ST_Extent(geom) AS box FROM boundaries.states WHERE state=$1
		    HAVING bool_and(geom IS NOT NULL AND ST_SRID(geom)=4326 AND ST_Dimension(geom)=2 AND NOT ST_IsEmpty(geom) AND ST_IsValid(geom))
		)
		SELECT ST_XMin(box),ST_YMin(box),ST_XMax(box),ST_YMax(box) FROM outline
	`, state).Scan(&e[0], &e[1], &e[2], &e[3])
	var pgErr *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pgErr) && pgErr.Code == "42P01") {
		return nil, ErrMissingOutline
	}
	if err != nil {
		return nil, err
	}
	if !e.valid() {
		return nil, ErrMissingOutline
	}
	return &e, nil
}

// Confirm fences state publication using the same lock as PublishState.
// Expansion after GDAL filtering could otherwise drop newly covered features.
func (e Extent) Confirm(ctx context.Context, tx pgx.Tx, state string) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared(hashtext('boundaries.states'))"); err != nil {
		return err
	}
	current, err := stateExtent(ctx, tx, state)
	if err != nil {
		return err
	}
	if *current != e {
		return fmt.Errorf("%w: state bounds changed during transformation", ErrValidation)
	}
	return nil
}
