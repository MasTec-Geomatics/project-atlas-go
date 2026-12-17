import sqlite3
import tempfile
import unittest
from pathlib import Path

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
            with self.assertRaises(ValueError):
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
            catalog.export(self.db, output)
            self.assertTrue((output / "atlas-sources/TX.json").is_file())
            self.db.execute("delete from proposal where method=1324")
            catalog.export(self.db, output)
            self.assertFalse((output / "atlas-sources/TX.json").exists())
            self.assertTrue((output / "atlas-sources/MS.json").is_file())
