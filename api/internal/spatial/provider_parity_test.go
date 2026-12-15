package spatial

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// These are the same input features exercised through Python stage and swap.
func testProviderParity(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	bin, err := exec.LookPath("ogr2ogr")
	if err != nil {
		t.Skip("ogr2ogr required")
	}
	raw, err := os.ReadFile("testdata/provider-parity.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct {
		Name                              string
		Properties                        json.RawMessage
		Filter                            map[string][]string
		Measured, Empty, Nonspatial, Null bool
	}
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	expected := map[string]error{
		"reserved": nil, "lettercase": nil,
		"filter": ErrMissingField, "aliases": ErrFieldConflict,
		"empty": ErrEmptyResult, "nonspatial": ErrMissingGeometry, "null": ErrMissingGeometry,
	}
	for _, f := range fixtures {
		t.Run(f.Name, func(t *testing.T) {
			want, ok := expected[f.Name]
			if !ok {
				t.Fatal("missing expected outcome")
			}
			delete(expected, f.Name)
			dir := t.TempDir()
			src := filepath.Join(dir, f.Name+".geojson")
			geom := `{"type":"Point","coordinates":[-97,31,12]}`
			if f.Null {
				geom = "null"
			}
			feature := fmt.Sprintf(`{"type":"Feature","properties":%s,"geometry":%s}`, f.Properties, geom)
			if f.Empty {
				feature = ""
			}
			if err := os.WriteFile(src, []byte(`{"type":"FeatureCollection","features":[`+feature+`]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			driver := "GeoJSON"
			if f.Measured || f.Nonspatial {
				driver = "GPKG"
				flag, value := "-dim", "XYZM"
				if f.Nonspatial {
					flag, value = "-nlt", "NONE"
				}
				gpkg := filepath.Join(dir, f.Name+".gpkg")
				if output, err := exec.CommandContext(ctx, bin, "-f", driver, flag, value, gpkg, src).CombinedOutput(); err != nil {
					t.Fatalf("fixture: %v %s", err, output)
				}
				src = gpkg
			}
			var transformed bytes.Buffer
			if err := Transform(ctx, bin, src, driver, "", 4096, &transformed); err != nil {
				t.Fatal(err)
			}
			var id int64
			if err := pool.QueryRow(ctx, `WITH d AS (INSERT INTO atlas_etl.datasets(publication_schema,publication_table) VALUES('hydro',$1) RETURNING id)
 INSERT INTO atlas_etl.executions(dataset_id,state,requested_by,configuration_snapshot,status,owner_attempt)
 SELECT id,'TX','fixture','{}','running',1 FROM d RETURNING id`, f.Name).Scan(&id); err != nil {
				t.Fatal(err)
			}
			_, stageErr := Stage(ctx, pool, &transformed, StageOptions{ExecutionID: id, Attempt: 1, SourceOrdinal: 1, Keep: f.Filter})
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if stageErr == nil {
				stageErr = PublishState(ctx, tx, id, 1)
			}
			if !errors.Is(stageErr, want) {
				t.Fatalf("expected %v, got %v", want, stageErr)
			}
			if want != nil {
				return
			}
			var attrs bool
			var query string
			switch f.Name {
			case "reserved":
				query = `SELECT source_id=7 AND source_state='Texas' AND acres=123456789.12345
                    AND ST_SRID(geom)=4326 AND ST_NDims(geom)=2 AND ST_AsText(geom)='POINT(-97 31)'
                    FROM hydro.reserved_tx`
			case "lettercase":
				query = `SELECT name='A' AND name2='B' FROM hydro.lettercase_tx`
			}
			if err := tx.QueryRow(ctx, query).Scan(&attrs); err != nil || !attrs {
				t.Fatalf("provider values changed: %v", err)
			}
		})
	}
	if len(expected) > 0 {
		t.Fatalf("unexercised fixtures: %v", expected)
	}
}
