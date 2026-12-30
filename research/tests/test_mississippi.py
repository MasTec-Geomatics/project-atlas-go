"""Reconcile the dated Mississippi pilots with the disabled import package."""

import csv
import json
import unittest
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

ROOT = Path(__file__).resolve().parents[1]


class MississippiTests(unittest.TestCase):
    def test_pilot_coverage(self):
        sources = json.loads((ROOT / "exports/atlas-sources/MS.json").read_text())
        with (ROOT / "states/ms/checks.csv").open(newline="") as stream:
            checks = list(csv.DictReader(stream))
        self.assertEqual(len(sources), 15)
        self.assertCountEqual([r["layer"] for r in checks], [s["layer"] for s in sources])
        by_layer = {s["layer"]: s for s in sources}
        self.assertEqual(sum(int(r["published_rows"]) for r in checks
                             if "archive" in r["scope"]), 312876)
        self.assertEqual(sum(int(r["published_rows"]) for r in checks
                             if r["scope"] == "full query"), 435029)
        for row in checks:
            source = by_layer[row["layer"]]
            with self.subTest(layer=row["layer"]):
                self.assertIs(source["is_enabled"], False)
                if row["layer"] == "land.plss_sections":
                    self.assertIn("BLM via MARIS", source["attribution"])
                    self.assertIn("geometry repair", source["attribution"])
                    self.assertEqual(row["published_rows"], "49865")
                self.assertEqual(source["state"], "MS")
                self.assertEqual(row["url"], source["download_url"])
                self.assertEqual(row["member"], source["source_layer"] or "")
                self.assertEqual(source["clip_to_state"], row["scope"] == "clipped archive")
                total, published = int(row["source_rows"]), int(row["published_rows"])
                self.assertGreater(published, 0)
                self.assertLessEqual(published, total)
                if source["access_type"] == "service":
                    query = parse_qs(urlsplit(row["url"]).query)
                    if row["layer"] != "utilities.water_wells":
                        self.assertEqual(query["where"], ["1=1"])
                    self.assertIn("FID", query["outFields"][0].split(","))
                    self.assertEqual(row["scope"], "full query")
                else:
                    self.assertGreater(int(row["archive_bytes"]), 0)
                    self.assertIn(row["scope"], {"full archive", "clipped archive"})
                if row["scope"] in {"full archive", "full query"}:
                    self.assertEqual(published, total)

    def test_mapped_wells_only(self):
        sources = json.loads((ROOT / "exports/atlas-sources/MS.json").read_text())
        wells = next(s for s in sources if s["layer"] == "utilities.water_wells")
        query = parse_qs(urlsplit(wells["download_url"]).query)
        self.assertEqual(query["where"], ["Latitude <> 0 AND Longitude <> 0"])
        self.assertEqual(query["outFields"], [
            "FID,PermitNumb,FIPWell_ID,WellDepth,County,Aquifer,Beneficial"
        ])
        self.assertIs(wells["is_enabled"], False)
        with (ROOT / "states/ms/checks.csv").open(newline="") as stream:
            row = next(r for r in csv.DictReader(stream) if r["layer"] == wells["layer"])
        self.assertEqual(int(row["source_rows"]), 181279 - 344)
