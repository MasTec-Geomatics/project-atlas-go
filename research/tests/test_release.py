import json
import sqlite3
import tempfile
import unittest
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

from scripts import catalog


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        db = catalog.connect(catalog.DB)
        self.addCleanup(db.close)
        self.db = sqlite3.connect(":memory:")
        self.addCleanup(self.db.close)
        db.backup(self.db)

    def test_review_only_texas_ble_and_land_comparisons(self):
        db = self.db
        self.assertEqual(
            db.execute("select layer from atlas_sources where legacy_id=8").fetchone(),
            ("hydro.flood_ble",),
        )
        self.assertFalse(
            db.execute(
                "select 1 from proposal join atlas_sources using(method) where legacy_id=8"
            ).fetchone()
        )
        self.assertNotIn(
            b"hydro.flood_ble", dict(catalog.source_files(db))["atlas-sources/TX.json"]
        )
        self.assertEqual(
            db.execute("""select legacy_id,method,title from crosswalk
            where state='MS' and legacy_id in (62,92) order by legacy_id""").fetchall(),
            [
                (62, 1313, "All Public Lands (150k-0)"),
                (92, 1313, "All Public Lands (150k-0)"),
            ],
        )

    def test_missing_permissions(self):
        db = self.db
        for clause in ("and dimension='database_storage'", ""):
            db.execute(
                "delete from permissions where policy=(select policy from proposal where method=1325) "
                + clause
            )
            with self.assertRaisesRegex(
                ValueError, "unqualified proposal|rights dimensions"
            ):
                catalog.validate(db)
            self.assertIsNone(
                db.execute(
                    "select method from import_candidates where method=1325"
                ).fetchone()
            )
            db.rollback()

    def test_backfill_and_revocation(self):
        db = self.db
        db.execute("""insert into verification_history(method,source,checked,result,observation)
                       select method,source,checked,'historical','Old documentation added later'
                       from verification_history where id=(select verification from proposal where method=1325)""")
        self.assertIsNotNone(
            db.execute("select 1 from import_candidates where method=1325").fetchone()
        )
        old = db.execute(
            "insert into policy(source,checked,rationale) values((select min(id) from evidence),'2009-01-01','Earlier assessment')"
        ).lastrowid
        db.execute(
            "insert into permissions select ?,dimension,'UNKNOWN' from permissions where policy=(select policy from proposal where method=1325)",
            (old,),
        )
        db.execute("insert into method_policy(method,policy) values(1325,?)", (old,))
        catalog.validate(db)
        self.assertIsNotNone(
            db.execute("select 1 from import_candidates where method=1325").fetchone()
        )
        db.execute("update policy set checked='2099-01-01' where id=?", (old,))
        self.assertIsNone(
            db.execute("select 1 from import_candidates where method=1325").fetchone()
        )

    def test_withdrawn_export(self):
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory)
            (output / "notes.md").touch()
            catalog.export(self.db, output)
            self.assertTrue((output / "atlas-sources/TX.json").is_file())
            self.db.execute("delete from proposal_options where method=1324")
            self.db.execute("delete from proposal where method=1324")
            catalog.export(self.db, output)
            self.assertFalse((output / "atlas-sources/TX.json").exists())
            self.assertTrue((output / "atlas-sources/MS.json").is_file())
            self.assertTrue((output / "notes.md").exists())

    def test_invalid_rebuild_is_retryable(self):
        from unittest.mock import patch

        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "copy.sqlite3"
            source = catalog.OUT / "catalog.sql"
            with patch.object(catalog, "OUT", path.parent):
                (path.parent / source.name).write_bytes(
                    source.read_bytes() + b"\ndelete from permissions;"
                )
                with self.assertRaisesRegex(
                    ValueError, "unqualified proposal|rights dimensions"
                ):
                    catalog.rebuild(path)
                self.assertFalse(path.exists())
            catalog.rebuild(path)
            with self.assertRaises(FileExistsError):
                catalog.rebuild(path)

    def test_missing_commit_rejects_snapshot_before_publish(self):
        from unittest.mock import patch

        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "copy.sqlite3"
            source = catalog.OUT / "catalog.sql"
            sql = source.read_text().rstrip()
            self.assertTrue(sql.endswith("COMMIT;"))
            with patch.object(catalog, "OUT", path.parent):
                (path.parent / source.name).write_text(sql.removesuffix("COMMIT;"))
                with self.assertRaisesRegex(ValueError, "snapshot"):
                    catalog.rebuild(path)
                self.assertFalse(path.exists())
            catalog.rebuild(path)
            with catalog.connect(path) as db:
                catalog.validate(db)
            db.close()

    def test_alabama_review_scope(self):
        db = self.db
        db.executescript("""
            insert into jurisdictions values ('AL','state','US'),('01001','county','AL'),('town','city','01001');
            update dataset_coverage set area='AL' where dataset=1038;
        """)
        catalog.validate(db)
        db.executescript("""
            insert into state_rounds select 'AL',1,source,checked from state_rounds where state='MS';
            insert into localities values('01001','AL','01001','Autauga County');
            insert into research_status select '01001',topic,'open',question from research_status where area='28001';
            insert into broader_coverage select 'AL',topic,1002,'Test only' from broader_coverage where state='MS';
        """)
        for area in ("AL", "01001", "town"):
            db.execute(
                "update dataset_coverage set area=? where area in ('AL','01001','town')",
                (area,),
            )
            with self.assertRaisesRegex(ValueError, "qualification missing"):
                catalog.validate(db)

        db.execute("""insert into qualification values
                    ('AL',1038,1038,'technical','Test route needs review',null,'2026-12-17')""")
        catalog.validate(db)

    def test_verified_import_projections(self):
        files = dict(catalog.source_files(self.db))
        ms = {s["layer"]: s for s in json.loads(files["atlas-sources/MS.json"])}
        self.assertNotIn("cultural.cemetery_points", ms)
        self.assertEqual(
            self.db.execute(
                "select decision from qualification where state='MS' and method=1336"
            ).fetchone(),
            ("technical",),
        )
        bridge = ms["transportation.railroad_bridges"]["attribution"]
        for phrase in ("2009", "MARIS", "April 2017", "2018"):
            self.assertIn(phrase, bridge)
        (transit,) = json.loads(files["atlas-sources/TX.json"])
        self.assertFalse(transit["is_enabled"])
        self.assertEqual(
            parse_qs(urlsplit(transit["download_url"]).query)["outFields"],
            [
                "OBJECTID,ntd_id,feed_id,shape_id,route_id,agency_id,route_short_name,route_long_name,route_desc,route_type,route_type_text,route_url,route_color,route_text_color,download_date,District,Shape__Length"
            ],
        )

    def test_federal_replacements_keep_history(self):
        rows = json.loads(
            dict(catalog.source_files(self.db))["atlas-sources/federal.json"]
        )
        by_layer = {s["layer"]: s for s in rows}
        for legacy, host in [
            (30, "earthquake.usgs.gov"),
            (36, "services3.arcgis.com"),
            (41, "www.eia.gov"),
            (42, "services3.arcgis.com"),
        ]:
            layer, original = self.db.execute(
                "select layer,config from atlas_sources where legacy_id=?", (legacy,)
            ).fetchone()
            self.assertEqual(
                urlsplit(json.loads(original)["download_url"]).hostname,
                "maps.nccs.nasa.gov",
            )
            source = by_layer[layer]
            self.assertEqual(urlsplit(source["download_url"]).hostname, host)
            self.assertTrue(source["clip_to_state"])
            self.assertFalse(source["is_enabled"])
        self.assertEqual(
            by_layer["soils.quaternary_faults"]["file_name"], "Qfaults_US_Database.shp"
        )
        self.assertEqual(
            by_layer["energy.power_plants"]["source_layer"], "PowerPlants_US_202108"
        )
        retail = parse_qs(
            urlsplit(
                by_layer["energy.retail_service_territories"]["download_url"]
            ).query
        )
        self.assertNotIn("TELEPHONE", retail["outFields"][0])
        self.assertNotIn("*", retail["outFields"][0])
