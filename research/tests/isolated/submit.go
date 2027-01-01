package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/execution"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/geography"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/registry"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"strings"
	"time"
)

func check(err error) {
	if err != nil {
		panic(err)
	}
}
func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if os.Getenv("PGUSER") != "atlas_dev" || len(os.Args) != 3 {
		panic("wrong research environment")
	}
	pool, err := pgxpool.New(ctx, "postgres://postgis/reference?sslmode=verify-full&sslrootcert=/db/ca.crt")
	check(err)
	defer pool.Close()
	if os.Args[1] == "seed" {
		var sources []registry.LegacySource
		check(json.NewDecoder(os.Stdin).Decode(&sources))
		if len(sources) != 24 {
			panic("unexpected seed count")
		}
		_, err = registry.NewStore(pool).ImportLegacy(ctx, "federal-verification", sources)
		check(err)
		for host, name := range map[string]string{"services6.arcgis.com": "faa_class_airspace_make_valid", "hazards.fema.gov": "fema_nfhl_make_valid", "energy.usgs.gov": "uspvdb_make_valid"} {
			result, err := pool.Exec(ctx, "update atlas_etl.providers set request_policy=request_policy||jsonb_build_object($1::text,true) where request_policy->'allowed_hosts' ? $2", name, host)
			check(err)
			if result.RowsAffected() != 1 {
				panic("provider count")
			}
		}
		fmt.Println("seeded", len(sources))
		return
	}
	var id int64
	check(pool.QueryRow(ctx, "SELECT dataset_id FROM atlas_etl.sources WHERE legacy_source_id=$1::text::bigint", os.Args[1]).Scan(&id))
	q, err := execution.New(pool)
	check(err)
	var batch []execution.Request
	for _, st := range geography.States() {
		if os.Args[2] == "ALL" || strings.Contains(","+os.Args[2]+",", ","+st.Code+",") {
			batch = append(batch, execution.Request{DatasetID: id, State: st.Code, FederalOnly: true})
		}
	}
	if len(batch) == 0 {
		panic("no states")
	}
	ids, err := q.Submit(ctx, "federal-verification", batch)
	check(err)
	fmt.Println("queued", len(ids))
}
