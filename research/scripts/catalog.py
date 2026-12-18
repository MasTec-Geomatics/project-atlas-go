"""Offline catalog maintenance. Run from any directory."""

import argparse
import csv
import io
import json
import os
import re
import sqlite3
import tempfile
from pathlib import Path
from urllib.parse import urlencode

ROOT = Path(__file__).resolve().parents[1]
DB = ROOT / "catalog/reference-catalog.sqlite3"
OUT = ROOT / "exports"
VIEWS = {
    "dispositions": "dispositions",
    "coverage-context": "coverage_context",
    "alternatives": "alternatives",
    "import-candidates": "import_candidates",
    "county-files": "jurisdiction_routes",
    "fields": "field_metadata",
    "atlas-sources": "mapping",
    "coverage-gaps": "gaps",
    "datasets": "inventory",
    "evidence": "evidence",
    "federal": "federal",
    "jurisdictions": "jurisdictions",
    "loader-candidates": "assessment",
    "local-checklist": "local_checklist",
    "mississippi": "mississippi",
    "pricing": "cost_detail",
    "reverification": "review_queue",
    "rights": "rights_matrix",
    "technical-checks": "technical_checks",
    "texas": "texas",
    "tx-ms": "crosswalk",
    "verification-history": "source_history",
}


def connect(path, readonly=True):
    db = sqlite3.connect(
        path.resolve().as_uri() + ("?mode=ro" if readonly else ""), uri=True
    )
    db.execute("PRAGMA foreign_keys=ON")
    return db


def schema(db):
    for migration in sorted((ROOT / "migrations").glob("*.sql")):
        db.executescript(migration.read_text(encoding="utf8"))


def sql_data(db):
    yield "BEGIN;"
    yield "PRAGMA defer_foreign_keys=ON;"
    for (table,) in db.execute(
        "SELECT name FROM sqlite_master WHERE type='table' ORDER BY name"
    ):
        cols = [
            f'quote("{row[1]}")' for row in db.execute(f'PRAGMA table_info("{table}")')
        ]
        for row in db.execute(f'SELECT {",".join(cols)} FROM "{table}" ORDER BY rowid'):
            yield f'INSERT INTO "{table}" VALUES({",".join(row)});'
    yield "COMMIT;"


def source_files(db):
    """Project reviewed proposals into the strict SourceTransfer array."""
    cur = db.execute(
        "select * from import_candidates left join proposal_options using(method) order by area,destination,method"
    )
    keys = [c[0] for c in cur.description]
    groups = {}
    for row in cur:
        p = dict(zip(keys, row))
        area = p["area"]
        url = p["endpoint"]
        if p["protocol"] == "ArcGIS REST":
            access = "service"
            url += "/query?" + urlencode(
                {"where": p["predicate"], "outFields": p["fields"], "f": "json"},
                safe="{}",
            )
        elif p["protocol"] == "Direct HTTP":
            access = "file"
        else:
            raise ValueError("unsupported proposal protocol")
        source = {
            "layer": p["destination"],
            "state": None if area == "US" else area,
            "download_url": url,
            "access_type": access,
            "format": p["format"],
            "source_layer": p["source_layer"],
            "file_name": p["file_name"],
            "license": p["license"],
            "attribution": p["attribution"],
            "keep": None,
            "clip_to_state": (
                p["destination"] != "boundaries.states"
                if area == "US"
                else bool(p["clip_to_state"])
            ),
            "is_enabled": False,
            "is_heavy": False,
        }
        groups.setdefault(area, []).append(source)
    for area, sources in groups.items():
        name = "federal" if area == "US" else area
        if not re.fullmatch("[A-Z]{2}|federal", name):
            raise ValueError("invalid export area")
        data = (json.dumps(sources, indent=2, ensure_ascii=False) + "\n").encode()
        if len(sources) > 500 or len(data) > 4 * 1024 * 1024:
            raise ValueError("Sources import limit")
        yield f"atlas-sources/{name}.json", data


def artifacts(db):
    yield from source_files(db)
    yield "catalog.sql", ("\n".join(sql_data(db)) + "\n").encode()
    for name, view in VIEWS.items():
        cur = db.execute(f'SELECT * FROM "{view}"')
        stream = io.StringIO(newline="")
        writer = csv.writer(stream, lineterminator="\n")
        writer.writerow(col[0] for col in cur.description)
        writer.writerows(
            sorted(cur, key=lambda r: tuple("" if v is None else str(v) for v in r))
        )
        yield name + ".csv", stream.getvalue().encode()


def rebuild(path):
    if path.exists():
        raise FileExistsError(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=path.parent) as directory:
        staged = Path(directory) / "catalog.sqlite3"
        db = connect(staged, False)
        try:
            schema(db)
            snapshot = (OUT / "catalog.sql").read_text(encoding="utf8")
            if not snapshot.startswith("BEGIN;\n"):
                raise ValueError("missing snapshot transaction")
            db.executescript(snapshot)
            if db.in_transaction:
                raise ValueError("uncommitted snapshot")
            validate(db)
            if not snapshot.rstrip().endswith("\nCOMMIT;"):
                raise ValueError("incomplete snapshot")
        finally:
            db.close()
        os.link(staged, path)


def validate(db):
    if db.execute("pragma integrity_check").fetchall() != [("ok",)]:
        raise ValueError("integrity")
    checks = {
        "unqualified proposal": "select method from proposal except select method from import_candidates",
        "duplicate disposition": "select state,dataset from dispositions group by state,dataset having count(*)<>1",
        "qualification missing": """with recursive scope(state,area) as (
                select state,state from state_rounds
                union
                select s.state,j.id from scope s join jurisdictions j on j.parent=s.area
            )
            select state,dataset from scope join dataset_coverage using(area)
            except select state,dataset from dispositions""",
        "qualification route": """select q.dataset from qualification q
            left join dispositions d using(state,dataset)
            left join import_candidates p on p.method=q.method
            left join inventory s on s.method=q.substitute
            where d.dataset is null or (q.decision='ready')<>(p.method is not null)
            or (q.decision='federal' and s.area<>'US') or q.dataset=s.dataset""",
        "qualification export": """select method from import_candidates where area in (select state from state_rounds)
            except select method from dispositions where decision='ready'""",
        "substitute scope": """select d.dataset from dispositions d
            join inventory s on s.method=d.substitute
            where s.area not in ('US',d.state,d.area)""",
        "broader scope": """select state from coverage_context
            where broader_scope not in (state,'US')""",
        "broader coverage": """select state,geoid,topic from local_checklist
            except select state,geoid,topic from coverage_context""",
        "proposal protocol": """select p.method from proposal p join loader_assessments a using(method)
            where case a.protocol
            when 'ArcGIS REST' then p.format<>'ESRIJSON' or trim(coalesce(p.predicate,''))=''
                 or trim(coalesce(p.fields,''))='' or p.source_layer is not null or p.file_name is not null
            when 'Direct HTTP' then p.predicate is not null or p.fields is not null
            else 1 end""",
        "foreign keys": "pragma foreign_key_check",
        "orphan dataset": "select id from datasets except select dataset from inventory",
        "missing evidence or assessment": "select id from access_methods except select method from inventory",
        "missing technical record": "select id from access_methods except select method from technical_checks",
        "missing policy": "select id from access_methods except select method from rights_matrix",
        "rights dimensions": "select id from policy except select policy from permissions group by policy having count(*)=10",
        "unmapped seeds": "select legacy_id from mapping where area='TX' except select legacy_id from crosswalk where state='MS'",
        "roster": "select state from state_rounds b where expected_localities<>(select count(*) from localities l where l.state=b.state)",
        "checklist": "select area from localities except select area from research_status group by area having count(*)=14",
        "unsupported local finding": """select area,topic from research_status where status='partial'
                                       except select area,topic from local_routes""",
    }
    for name, query in checks.items():
        if db.execute(query).fetchone():
            raise ValueError(name)


def check():
    original = connect(DB)
    expected = {name for name, _ in source_files(original)}
    present = {
        p.relative_to(OUT).as_posix() for p in (OUT / "atlas-sources").glob("*.json")
    }
    if expected != present:
        raise ValueError("stale or missing JSON source package")
    validate(original)
    with tempfile.TemporaryDirectory() as directory:
        work = Path(directory) / DB.name
        rebuild(work)
        replica = connect(work)
        query = "select type,name,sql from sqlite_master order by type,name"
        if original.execute(query).fetchall() != replica.execute(query).fetchall():
            raise ValueError("schema drift")
        for db in (original, replica):
            for name, data in artifacts(db):
                if (OUT / name).read_bytes() != data:
                    raise ValueError("export mismatch " + name)
            db.close()


def export(db, output):
    """Replace the generated set, retiring withdrawn scope packages."""
    validate(db)
    files = dict(artifacts(db))
    for name, data in files.items():
        path = output / name
        path.parent.mkdir(exist_ok=True, parents=True)
        path.write_bytes(data)
    for path in (output / "atlas-sources").glob("*.json"):
        if (
            re.fullmatch(r"(?:[A-Z]{2}|federal)\.json", path.name)
            and path.relative_to(output).as_posix() not in files
        ):
            path.unlink()


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("command", choices=["check", "export", "rebuild"])
    parser.add_argument("--output", type=Path, default=ROOT / "rebuilt.sqlite3")
    args = parser.parse_args()
    if args.command == "check":
        check()
    elif args.command == "rebuild":
        rebuild(args.output)
    else:
        catalog = connect(DB)
        try:
            export(catalog, OUT)
        finally:
            catalog.close()
    print(args.command, "OK")
