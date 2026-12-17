import json
import sqlite3
import unittest

from scripts import catalog


class QualificationTests(unittest.TestCase):
    def setUp(self):
        self.db = catalog.connect(catalog.DB)
        self.addCleanup(self.db.close)

    def test_all_original_ms_records_accounted_once(self):
        rows = self.db.execute(
            "select dataset from dispositions where state='MS'"
        ).fetchall()
        self.assertEqual(len(rows), 197)
        self.assertEqual(
            set(rows), set(self.db.execute("select dataset from mississippi"))
        )
        self.assertFalse(
            self.db.execute("""
            select dataset from dispositions where decision in ('alternative','federal')
            and substitute_url is null""").fetchall()
        )

    def test_ready_exactly_matches_exports(self):
        ready = self.db.execute("""
            select destination from dispositions where state='MS' and decision='ready'
        """).fetchall()
        sources = json.loads(
            dict(catalog.source_files(self.db))["atlas-sources/MS.json"]
        )
        layers = {s["layer"] for s in sources}
        self.assertEqual(len(layers), len(sources))
        self.assertEqual(layers, {r[0] for r in ready})
        self.assertTrue(
            {
                "transportation.roads",
                "land.plss_sections",
                "hydro.stream_gages",
                "transportation.evacuation_routes",
                "transportation.railroad_bridges",
            }
            <= layers
        )

    def test_missing_or_inconsistent_disposition_rejected(self):
        temp = sqlite3.connect(":memory:")
        self.addCleanup(temp.close)
        self.db.backup(temp)
        for sql in [
            "delete from qualification where decision='ready'",
            "update qualification set decision='technical' where decision='ready'",
        ]:
            temp.execute(sql)
            with self.assertRaisesRegex(ValueError, "qualification"):
                catalog.validate(temp)
            temp.rollback()

    def test_reject_cross_state_fallbacks(self):
        temp = sqlite3.connect(":memory:")
        self.addCleanup(temp.close)
        self.db.backup(temp)
        for sql in [
            "update qualification set substitute=1008 where method=1166",
            "update broader_coverage set method=1008 where state='MS' and topic='land'",
        ]:
            temp.execute(sql)
            with self.assertRaisesRegex(ValueError, "scope"):
                catalog.validate(temp)
            temp.rollback()

    def test_state_clip_and_crosswalk(self):
        rows = json.loads(dict(catalog.source_files(self.db))["atlas-sources/MS.json"])
        self.assertEqual(
            {s["layer"] for s in rows if s["clip_to_state"]},
            {"hydro.levees", "hydro.stream_gages"},
        )
        self.assertFalse(
            self.db.execute("""
          select c.legacy_id from comparison c join access_methods a on a.id=c.method
          join qualification q on q.dataset=a.dataset and q.state=c.state
          where q.decision='ready' and c.method<>q.method""").fetchall()
        )
