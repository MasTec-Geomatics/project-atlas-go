"""Keep the Texas qualification evidence and proposed field selections in sync."""

import csv
import json
import unittest
from collections import Counter
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

ROOT = Path(__file__).resolve().parents[1]
TX = ROOT / "states" / "tx"


class TexasTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        with (ROOT / "exports" / "atlas-sources.csv").open(newline="") as stream:
            cls.seeds = {
                row["legacy_id"]: json.loads(row["config"])
                for row in csv.DictReader(stream) if row["area"] == "TX"
            }

    def test_every_seed_reviewed_once(self):
        with (TX / "checks.csv").open(newline="") as stream:
            rows = list(csv.DictReader(stream))
        self.assertEqual(len(self.seeds), 88)
        self.assertCountEqual([r["id"] for r in rows], self.seeds.keys())
        # Match the dated report, including the distinction between live and replay.
        self.assertEqual(Counter(row["publication"] for row in rows), {
            "full query": 8, "one projected ID": 6, "sample": 46,
            "cached county": 21, "cached query": 1, "cached XML": 1, "": 5,
        })
        for group, total in (("full query", 1317), ("cached county", 9428)):
            self.assertEqual(sum(int(r["published_rows"]) for r in rows
                                 if r["publication"] == group), total)
        for row in rows:
            seed = self.seeds[row["id"]]
            if row["publication"] == "cached XML":
                self.assertEqual((row["id"], row["published_rows"]), ("38", "56"))
            if not row["publication"]:
                self.assertIn(row["id"], {"9", "10", "11", "12", "13"})
            self.assertEqual(row["layer"], seed["layer"])
            self.assertEqual(row["source"], seed["access_type"])
            if row["source"] == "share":
                self.assertEqual(row["share_files"], "255")
            if row["publication"] == "cached query":
                self.assertEqual((row["id"], row["sample_id"]), ("35", "339"))
            if row["publication"] in ("one projected ID", "sample", "cached query"):
                self.assertTrue(row["sample_id"].isdigit())
                self.assertEqual(row["published_rows"], "1")
            if row["distinct_ids"]:
                self.assertEqual(row["count"], row["distinct_ids"])
            if row["publication"] == "cached county":
                token = {"62": "099", "65": "103", "66": "103"}.get(row["id"], "397")
                self.assertEqual(row["sample_id"], token)
                self.assertEqual(row["source"], "share")
            if row["publication"] in ("full query", "cached county"):
                self.assertGreater(int(row["published_rows"]), 0)
                self.assertEqual(row["count"], row["published_rows"])

    def test_projection_only_changes_outfields(self):
        proposals = json.loads((TX / "corrections.json").read_text())
        expected = {
            "20": "OBJECTID DamName Ownerld Alias ShortName OffChannel Cooling Hydropower "
                  "Industrial Irrigation Mining Municipal Other Recreation Centroid_L Centroid_1 "
                  "FID_ Reservoir_ DamLatitud DamLongitu Original_C FloodContr Livestock_ "
                  "water_qual WatershedA Shape_Leng Inpoundmen",
            "27": "objectid rockunit_cd beg_origin_cd rockunit_id c m y k pattern_id p_c p_m p_y p_k",
            "28": "objectid fault_cd beg_origin_cd",
        }
        self.assertCountEqual([r["layer"] for r in proposals],
                              [self.seeds[k]["layer"] for k in expected])
        for key, names in expected.items():
            seed = self.seeds[key]
            row = next(r for r in proposals if r["layer"] == seed["layer"])
            self.assertIs(row["is_enabled"], False)
            self.assertIs(row["is_heavy"], True)
            for name in ("state", "access_type", "format", "clip_to_state", "keep"):
                self.assertEqual(row[name], seed[name])
            before, after = [urlsplit(r["download_url"]) for r in (seed, row)]
            self.assertEqual(before._replace(query=""), after._replace(query=""))
            query = parse_qs(before.query)
            query["outFields"] = [",".join(names.split())]
            self.assertEqual(parse_qs(after.query), query)

    def test_alternate_service_layers_are_disabled(self):
        rows = json.loads((TX / "alternatives.json").read_text())
        paths = ["Segments_Current/FeatureServer/0", "Segments_Current/FeatureServer/1",
                 "Assessment_Units_Current/FeatureServer/1", "Assessment_Units_Current/FeatureServer/0",
                 "SWQM_Stations/FeatureServer/0"]
        self.assertEqual(len(rows), len(paths))
        for i, (row, path) in enumerate(zip(rows, paths), 9):
            seed = self.seeds[str(i)]
            self.assertIs(row["is_enabled"], False)
            self.assertIs(row["is_heavy"], True)
            self.assertIn("Rights pending review", row["license"])
            self.assertIn("TCEQ", row["attribution"])
            for key in ("layer", "state", "access_type", "format", "clip_to_state", "keep"):
                self.assertEqual(row[key], seed[key])
            self.assertEqual(row["download_url"],
                             "https://services2.arcgis.com/LYMgRMwHfrWWEg3s/arcgis/rest/services/"
                             f"TCEQ_{path}/query?where=1%3D1&outFields=%2A&f=json")
