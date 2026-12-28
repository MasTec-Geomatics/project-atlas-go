"""Offline GDAL replay of the FEMA NFHL layer 28 field projection."""

import csv
import json
import re
import subprocess
import tempfile
from urllib.parse import parse_qs, urlencode, urlsplit
from pathlib import Path

# Field names and types from the 2026-12-28 layer metadata. Geometry is
# returned separately by the ArcGIS adapter. All values below are synthetic.
FIELDS = {
    "String": "GFID DFIRM_ID VERSION_ID FLD_AR_ID STUDY_TYP FLD_ZONE ZONE_SUBTY "
              "SFHA_TF V_DATUM LEN_UNIT VEL_UNIT AR_REVERT AR_SUBTRV DUAL_ZONE SOURCE_CIT",
    "Double": "STATIC_BFE DEPTH VELOCITY BFE_REVERT DEP_REVERT SHAPE.STArea() SHAPE.STLength()",
    "OID": "OBJECTID",
    "GlobalID": "GlobalID",
}
COMPUTED = {"SHAPE.STArea()", "SHAPE.STLength()"}


def replay(path, excluded):
    fields = [
        {"name": name, "type": "esriFieldType" + kind}
        for kind, names in FIELDS.items()
        for name in names.split() if name not in excluded
    ]
    values = {"String": "X", "Double": 1.5, "OID": 7,
              "GlobalID": "{00000000-0000-0000-0000-000000000007}"}
    attributes = {f["name"]: values[f["type"].removeprefix("esriFieldType")] for f in fields}
    path.write_text(json.dumps({
        "geometryType": "esriGeometryPolygon",
        "spatialReference": {"wkid": 4269},
        "fields": fields,
        "features": [{"attributes": attributes, "geometry": {
            "rings": [[[-77, 39], [-77, 39.01], [-76.99, 39], [-77, 39]]]
        }}],
    }))
    output = subprocess.check_output([
        "ogr2ogr", "-if", "ESRIJSON", "-f", "GeoJSONSeq", "-lco", "RS=NO",
        "-lco", "COORDINATE_PRECISION=15", "-dim", "XY", "-t_srs", "EPSG:4326",
        "/vsistdout/", str(path),
    ])
    feature = json.loads(output)
    if not feature["geometry"]["coordinates"]:
        raise ValueError("missing geometry")
    return feature["properties"]


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as directory:
        source = Path(directory) / "sample.json"
        full = replay(source, set())
        projected = replay(source, COMPUTED)
    invalid = {key for key in full if not re.fullmatch("[a-z_][a-z0-9_]{0,62}", key.lower())}
    if invalid != COMPUTED or projected != {k: v for k, v in full.items() if k not in COMPUTED}:
        raise ValueError((invalid, projected))
    expected = {name for names in FIELDS.values() for name in names.split()} - COMPUTED
    if projected.keys() != expected or len({key.lower() for key in projected}) != len(expected):
        raise ValueError("lost or conflicting projected fields")

    # Print a research candidate only. Preserve the seed predicate and templates.
    inventory = Path(__file__).resolve().parents[1] / "exports" / "atlas-sources.csv"
    with inventory.open(newline="") as rows:
        seed = next(row for row in csv.DictReader(rows) if row["legacy_id"] == "7")
    endpoint = urlsplit(seed["endpoint"])
    query = parse_qs(endpoint.query, strict_parsing=True)
    if seed["layer"] != "hydro.flood_fema" or query["outFields"] != ["*"]:
        raise ValueError("review changed FEMA seed before applying the projection")
    query["outFields"] = [",".join(projected)]
    url = endpoint._replace(query=urlencode(query, doseq=True, safe="{},")).geturl()
    package = inventory.parents[1] / "federal" / "corrections.json"
    corrections = json.loads(package.read_text())
    flood = [row for row in corrections if row["layer"] == seed["layer"]]
    if len(flood) != 1 or flood[0]["download_url"] != url or flood[0]["is_enabled"]:
        raise ValueError("FEMA correction differs from the disabled, tested projection")
    print(url)
