package spatial

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestPublicationKeepsExistingSlicesAndRejectsInvalidGeometry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx, "postgis/postgis:18-3.6", postgres.WithDatabase("reference"), postgres.BasicWaitStrategies())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if err := container.Terminate(ctx); err != nil {
			t.Error(err)
		}
	})
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if err := migrations.Up(ctx, migrations.Reference, dsn); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, `
		INSERT INTO atlas_etl.datasets (publication_schema, publication_table) VALUES ('hydro', 'streams');
		INSERT INTO atlas_etl.executions (dataset_id, state, requested_by, configuration_snapshot, status, owner_attempt)
		VALUES (1,'TX','fixture','{}','running',1);
		CREATE TABLE boundaries.states (state text, geom geometry(Geometry,4326));
		INSERT INTO boundaries.states VALUES ('TX', ST_MakeEnvelope(-100,28,-94,34,4326));
		CREATE TABLE hydro.streams (
			id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, state text NOT NULL,
			geom geometry(Geometry,4326), label text
		);
		INSERT INTO hydro.streams (state,geom,label) VALUES
			('OK',ST_SetSRID(ST_Point(-96,35),4326),'keep'),
			('TX',ST_SetSRID(ST_Point(-96,31),4326),'old');
		CREATE VIEW hydro.streams_tx AS SELECT * FROM hydro.streams WHERE state = 'TX';
	`); err != nil {
		t.Fatal(err)
	}
	const valid = `{"type":"Feature","properties":{"NAME":"new","state":"provider","units":7,"optional":null,"gml_id":"feature.1"},"geometry":{"type":"LineString","coordinates":[[-102,31],[-97,31]]}}`
	const bad = `{"type":"Feature","properties":{"Label":"invalid"},"geometry":{"type":"Polygon","coordinates":[[[-99,30],[-96,32],[-99,32],[-96,30],[-99,30]]]}}`
	options := StageOptions{ExecutionID: 1, Attempt: 1, SourceOrdinal: 1, ClipToState: true, FieldMapping: map[string]string{"NAME": "label"}}
	t.Run("unsafe inputs do not replace the published slice", func(t *testing.T) {
		for _, tc := range []struct {
			data string
			want error
		}{
			{strings.Repeat("x", 16<<20), ErrFeatureSize},
			// USFWS Alabama 93894 after the historical seven-decimal conversion.
			{`{"type":"Feature","properties":{},"geometry":{"type":"MultiPolygon","coordinates":[[[[-86.7257602,35.0000957],[-86.7252553,35.0000959],[-86.7252553,35.0000959],[-86.7257602,35.0000957],[-86.7257602,35.0000957]]]]}}`, ErrInvalidGeometry},
			{`{"type":"Feature","properties":{"NAME":"wetland"},"geometry":null}`, ErrMissingGeometry},
			{"", ErrEmptyResult},
		} {
			_, err := Stage(ctx, pool, strings.NewReader(tc.data), options)
			if err == nil {
				tx, beginErr := pool.Begin(ctx)
				if beginErr != nil {
					t.Fatal(beginErr)
				}
				err = PublishState(ctx, tx, 1, 1)
				_ = tx.Rollback(ctx)
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
			var old string
			if err := pool.QueryRow(ctx, "SELECT label FROM hydro.streams_tx").Scan(&old); err != nil || old != "old" {
				t.Fatalf("unsafe input affected previous slice %q %v", old, err)
			}
		}
	})
	t.Run("federal prefilter respects state scope and detects stale bounds", func(t *testing.T) {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if extent, err := FederalExtent(ctx, tx, 1, 1); err != nil || extent != nil {
			t.Fatalf("state-specific prefilter %v %v", extent, err)
		}
		if _, err := tx.Exec(ctx, "UPDATE atlas_etl.executions SET federal_only=true WHERE id=1"); err != nil {
			t.Fatal(err)
		}
		extent, err := FederalExtent(ctx, tx, 1, 1)
		if err != nil || extent == nil || *extent != (Extent{-100, 28, -94, 34}) {
			t.Fatalf("wrong extent %v %v", extent, err)
		}
		if err := extent.Confirm(ctx, tx, "TX"); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, "UPDATE boundaries.states SET geom=ST_MakeEnvelope(-103,28,-94,34,4326) WHERE state='TX'"); err != nil {
			t.Fatal(err)
		}
		if err := extent.Confirm(ctx, tx, "TX"); !errors.Is(err, ErrValidation) {
			t.Fatalf("expanded outline accepted: %v", err)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM boundaries.states"); err != nil {
			t.Fatal(err)
		}
		if _, err := FederalExtent(ctx, tx, 1, 1); !errors.Is(err, ErrMissingOutline) {
			t.Fatalf("missing state outline accepted: %v", err)
		}
		if _, err := tx.Exec(ctx, "UPDATE atlas_etl.datasets SET publication_schema='boundaries',publication_table='states' WHERE id=1"); err != nil {
			t.Fatal(err)
		}
		if extent, err := FederalExtent(ctx, tx, 1, 1); err != nil || extent != nil {
			t.Fatalf("state refresh requires old outline %v %v", extent, err)
		}
	})
	ambiguous := options
	ambiguous.FieldMapping = map[string]string{"NAME": "label", "name": "other"}
	if _, err := Stage(ctx, pool, strings.NewReader(valid), ambiguous); !errors.Is(err, ErrStage) {
		t.Fatalf("duplicate case-insensitive mapping accepted: %v", err)
	}
	for _, fixture := range []struct {
		payload string
		reject  bool
	}{
		{bad, true}, {valid, false},
	} {
		if _, err := Stage(ctx, pool, strings.NewReader(fixture.payload), options); err != nil {
			t.Fatal(err)
		}
		if !fixture.reject {
			for _, ordinal := range []int32{1, 2} {
				partition := options
				partition.PartitionScope = 1
				partition.SourceOrdinal = ordinal
				if _, err := Stage(ctx, pool, strings.NewReader(fixture.payload), partition); err != nil {
					t.Fatal(err)
				}
			}
		}
		if !fixture.reject {
			for _, relation := range []string{"streams", "streams_tx"} {
				attempt, err := pool.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				err = PublishState(ctx, attempt, 1, 1)
				_ = attempt.Rollback(ctx)
				if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "unapproved") {
					t.Fatalf("unapproved %s was not refused: %v", relation, err)
				}
				if _, err := pool.Exec(ctx, "INSERT INTO atlas_etl.publication_relations (dataset_id,relation_name,relation_oid,allow_view_expansion) VALUES (1,$1,to_regclass('hydro.'||$1),$1='streams_tx')", relation); err != nil {
					t.Fatal(err)
				}
			}
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		err = PublishState(ctx, tx, 1, 1)
		if fixture.reject {
			_ = tx.Rollback(ctx)
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("invalid candidate returned %v", err)
			}
			var current string
			if err := pool.QueryRow(ctx, "SELECT label FROM hydro.streams_tx").Scan(&current); err != nil || current != "old" {
				t.Fatalf("invalid candidate changed previous data: %s %v", current, err)
			}
			continue
		}
		if err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := Stage(ctx, pool, strings.NewReader(valid), StageOptions{ExecutionID: 1, SourceOrdinal: 1, Attempt: 2}); err == nil {
		t.Error("unowned staging accepted")
	}
	if _, err := pool.Exec(ctx, "INSERT INTO atlas_etl.executions (dataset_id,state,requested_by,configuration_snapshot,status,owner_attempt) VALUES (1,'OK','fixture','{}','running',1)"); err != nil {
		t.Fatal(err)
	}
	options.ExecutionID = 2
	options.ClipToState = false
	if _, err := Stage(ctx, pool, strings.NewReader(strings.Replace(valid, `"units":7`, `"units":"unknown"`, 1)), options); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = PublishState(ctx, tx, 2, 1)
	_ = tx.Rollback(ctx)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "units") || !strings.Contains(err.Error(), "numeric") || !strings.Contains(err.Error(), "text") {
		t.Errorf("schema mismatch was not diagnosed: %v", err)
	}
	var premature bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid='hydro.streams'::regclass AND attname='optional')").Scan(&premature); err != nil || premature {
		t.Errorf("type inferred from null: %v", err)
	}
	var published bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM hydro.streams_tx WHERE label='new' AND source_state='provider' AND units=7
			AND ST_XMin(geom)=-100 AND ST_SRID(geom)=4326
		) AND EXISTS (SELECT 1 FROM hydro.streams WHERE state='OK' AND label='keep')
		AND (SELECT row_count FROM atlas_etl.publications WHERE execution_id=1)=1
		AND NOT EXISTS (SELECT 1 FROM atlas_etl.staged_features WHERE execution_id=1)
	`).Scan(&published); err != nil || !published {
		t.Fatalf("publication did not preserve and replace the correct data: %v %v", published, err)
	}
	if _, err := Stage(ctx, pool, strings.NewReader(strings.Replace(valid, `"optional":null`, `"optional":12`, 1)), options); err != nil {
		t.Fatal(err)
	}
	t.Run("valid federal candidates outside the outline leave the previous slice intact", func(t *testing.T) {
		probe, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = probe.Rollback(ctx) }()
		if _, err := probe.Exec(ctx, `UPDATE atlas_etl.executions SET federal_only=true WHERE id=2;
 INSERT INTO boundaries.states VALUES ('OK',ST_MakeEnvelope(-101,34,-98,36,4326))`); err != nil {
			t.Fatal(err)
		}
		if err := PublishState(ctx, probe, 2, 1); !errors.Is(err, ErrOutsideCoverage) {
			t.Fatalf("expected verified no overlap, got %v", err)
		}
		var preserved bool
		if err := probe.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM hydro.streams WHERE state='OK' AND label='keep')
 AND NOT EXISTS(SELECT 1 FROM atlas_etl.publications WHERE execution_id=2)
 AND NOT EXISTS(SELECT 1 FROM atlas_etl.staged_features WHERE execution_id=2 AND attempt=1)`).Scan(&preserved); err != nil || !preserved {
			t.Fatalf("unexpected publication or staging state: %v", err)
		}
	})
	t.Run("federal-only publication requires an outline and clips even when the source flag is false", func(t *testing.T) {
		for _, outline := range []bool{false, true} {
			func() {
				probe, err := pool.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = probe.Rollback(ctx) }()
				if _, err := probe.Exec(ctx, "UPDATE atlas_etl.executions SET federal_only=true WHERE id=2"); err != nil {
					t.Fatal(err)
				}
				if outline {
					if _, err := probe.Exec(ctx, "INSERT INTO boundaries.states VALUES ('OK', ST_MakeEnvelope(-101,30,-98,32,4326))"); err != nil {
						t.Fatal(err)
					}
				}
				err = PublishState(ctx, probe, 2, 1)
				if !outline {
					if !errors.Is(err, ErrValidation) {
						t.Fatalf("published without an outline: %v", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				var clipped bool
				if err := probe.QueryRow(ctx, "SELECT ST_XMin(geom)=-101 AND ST_XMax(geom)=-98 FROM hydro.streams_ok").Scan(&clipped); err != nil || !clipped {
					t.Fatalf("federal line escaped outline: %v", err)
				}
			}()
		}
	})
	t.Run("adopted view keeps its restricted projection", func(t *testing.T) {
		restricted, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = restricted.Rollback(ctx) }()
		if _, err := restricted.Exec(ctx, "CREATE VIEW hydro.streams_ok AS SELECT id,state,geom,label FROM hydro.streams WHERE state='OK'; INSERT INTO atlas_etl.publication_relations (dataset_id,relation_name,relation_oid) VALUES (1,'streams_ok','hydro.streams_ok'::regclass)"); err != nil {
			t.Fatal(err)
		}
		if err := PublishState(ctx, restricted, 2, 1); err != nil {
			t.Fatal(err)
		}
		var exposed bool
		if err := restricted.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid='hydro.streams_ok'::regclass AND attname='optional')").Scan(&exposed); err != nil || exposed {
			t.Fatalf("restricted view gained a new field: %v", err)
		}
	})
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := PublishState(ctx, tx, 2, 1); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var typed bool
	if err := pool.QueryRow(ctx, "SELECT pg_typeof(optional)='numeric'::regtype AND optional=12 FROM hydro.streams_ok").Scan(&typed); err != nil || !typed {
		t.Fatalf("late numeric inference failed: %v", err)
	}

	t.Run("worker-created views follow new attributes", func(t *testing.T) {
		expand, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = expand.Rollback(ctx) }()
		if _, err := expand.Exec(ctx, "ALTER TABLE hydro.streams ADD COLUMN next_attribute text"); err != nil {
			t.Fatal(err)
		}
		if err := ensureRelation(ctx, expand, 1, "streams_ok", "hydro.streams_ok", "", "CREATE OR REPLACE VIEW hydro.streams_ok AS SELECT * FROM hydro.streams WHERE state='OK'"); err != nil {
			t.Fatal(err)
		}
		if _, err := expand.Exec(ctx, "SELECT next_attribute FROM hydro.streams_ok"); err != nil {
			t.Fatal(err)
		}
	})
	// Approval checks alone must not block QGIS reads of the shared table.
	t.Run("approval permits reads and fences replacement", func(t *testing.T) {
		check, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = check.Rollback(ctx) }()
		if err := ensureRelation(ctx, check, 1, "streams", "hydro.streams", "", ""); err != nil {
			t.Fatal(err)
		}
		reader, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = reader.Rollback(ctx) }()
		if _, err := reader.Exec(ctx, "LOCK TABLE hydro.streams IN ACCESS SHARE MODE NOWAIT"); err != nil {
			t.Fatalf("approval blocked readers: %v", err)
		}
		if _, err := reader.Exec(ctx, "LOCK TABLE hydro.streams IN ACCESS EXCLUSIVE MODE NOWAIT"); err == nil {
			t.Fatal("approval allowed replacement")
		}
	})
	t.Run("provider comparison", func(t *testing.T) { testProviderParity(t, ctx, pool) })
	replaced, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = replaced.Rollback(ctx) }()
	if _, err := replaced.Exec(ctx, "DROP VIEW hydro.streams_ok"); err != nil {
		t.Fatal(err)
	}
	err = ensureRelation(ctx, replaced, 1, "streams_ok", "hydro.streams_ok", "CREATE VIEW hydro.streams_ok AS SELECT * FROM hydro.streams", "")
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("missing approved view must require reconciliation: %v", err)
	}
	if _, err := replaced.Exec(ctx, "CREATE VIEW hydro.streams_ok AS SELECT * FROM hydro.streams"); err != nil {
		t.Fatal(err)
	}
	err = ensureRelation(ctx, replaced, 1, "streams_ok", "hydro.streams_ok", "", "")
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("approval survived a replacement: %v", err)
	}
}
