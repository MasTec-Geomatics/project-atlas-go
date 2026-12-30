import re
import sqlite3
import unittest

from scripts import catalog


class CatalogTests(unittest.TestCase):
    def setUp(self):
        self.db = catalog.connect(catalog.DB)
        self.addCleanup(self.db.close)

    def test_round_trip(self):
        catalog.check()

    def test_seed_identity(self):
        source = (catalog.ROOT.parent / "docs/source-inventory.md").read_text()
        rows = re.findall(
            r"^\| (\d+) \| `([^`]+)` \| (Federal|TX) \| ([^|]+) \| ([^|]+) \|",
            source,
            re.MULTILINE,
        )
        expected = [
            (int(i), layer, "US" if area == "Federal" else area, adapter, fmt)
            for i, layer, area, adapter, fmt in rows
        ]
        self.assertEqual(112, len(expected))
        self.assertEqual(
            expected,
            self.db.execute(
                "select legacy_id,layer,area,adapter,format from mapping order by legacy_id"
            ).fetchall(),
        )
        self.assertFalse(
            self.db.execute("""
            select * from mapping where endpoint is not json_extract(config,'$.download_url')
            or layer is not json_extract(config,'$.layer')""").fetchall()
        )

    def test_roster(self):
        expected = {
            "boundaries",
            "land",
            "control",
            "energy",
            "utilities",
            "transportation",
            "hydrography",
            "flood",
            "geology",
            "environment",
            "cultural",
            "elevation",
            "imagery",
            "uav",
        }
        counties = self.db.execute(
            "select area from localities where state='MS'"
        ).fetchall()
        self.assertEqual(82, len(counties))
        for county in counties:
            self.assertEqual(
                expected,
                {
                    r[0]
                    for r in self.db.execute(
                        "select topic from research_status where area=?", county
                    )
                },
            )

    def test_reject_lost_observations(self):
        copy = sqlite3.connect(":memory:")
        self.addCleanup(copy.close)
        self.db.backup(copy)
        copy.execute("delete from verification_history where method=1001")
        with self.assertRaises(ValueError):
            catalog.validate(copy)

    def test_manifests(self):
        rows = self.db.execute("""
            select vintage, count(distinct area),sum(bytes)
            from distribution where area in (select area from localities where state='MS')
            group by vintage order by vintage""").fetchall()
        self.assertEqual(
            rows,
            [
                ("2023", 82, 46300030004),
                ("2024", 82, 773210783),
                ("2025", 82, 242802770474),
            ],
        )

    def test_imports(self):
        import json

        groups = dict(catalog.source_files(self.db))
        for scope, count in [("federal", 5), ("MS", 15), ("TX", 1)]:
            sources = json.loads(groups[f"atlas-sources/{scope}.json"])
            self.assertEqual(len(sources), count)
            for source in sources:
                self.assertEqual(source["state"], None if scope == "federal" else scope)
                self.assertIs(source["is_enabled"], False)
                self.assertTrue(source["license"] and source["attribution"])
                self.assertTrue(source["download_url"].startswith("https://"))

    def test_proposal_revocation(self):
        copy = sqlite3.connect(":memory:")
        self.addCleanup(copy.close)
        self.db.backup(copy)
        method = copy.execute("select min(method) from proposal").fetchone()[0]
        for statement in [
            "update access_methods set access='UNKNOWN' where id=?",
            "update assessment set compatibility='display' where method=?",
            "update verification_history set result='unresolved' where method=?",
            """insert into method_policy(method,policy) select ?,max(id) from policy""",
            """insert into verification_history(method,source,checked,result,observation)
                values(?,(select min(id) from evidence),'2099-01-01','failed','Test only')""",
        ]:
            with self.subTest(statement=statement):
                copy.execute(statement, (method,))
                with self.assertRaisesRegex(ValueError, "unqualified proposal"):
                    catalog.validate(copy)
                copy.rollback()

    def test_legacy_observations(self):
        self.assertEqual(
            self.db.execute(
                "select result from inventory where method=1007"
            ).fetchone(),
            ("metadata",),
        )
        self.assertEqual(
            self.db.execute("""select count(distinct method) from verification_history
            where method<1000""").fetchone(),
            (69,),
        )
        self.assertEqual(
            self.db.execute("""select count(*) from source_history
            where method in (1005,1006) and url like '%ab6b5931326c%'""").fetchone(),
            (2,),
        )

    def test_retained_history(self):
        # Pins the inherited observations independently of later Atlas additions.
        import hashlib
        import json

        rows = self.db.execute("""
          select id,method,checked,result,observation,url from source_history
          where method<1000 and id<= 865
          order by id""").fetchall()
        self.assertEqual(len(rows), 85)
        self.assertEqual(
            hashlib.sha256(json.dumps(rows).encode()).hexdigest(),
            "c8cfaea65473b6507aafbb43cc7295e6e4dfca030ce68aa305b0ac1d56fe4225",
        )
