-- Only explicitly reviewed, create-only proposals. Coverage and endpoint come from the method.
CREATE TABLE proposal(
 method INTEGER PRIMARY KEY REFERENCES access_methods,
 format TEXT NOT NULL,source_layer TEXT,file_name TEXT,
 predicate TEXT,fields TEXT,license TEXT NOT NULL CHECK(length(license)>0),
 attribution TEXT NOT NULL CHECK(length(attribution)>0),
 verification INTEGER NOT NULL REFERENCES verification_history,
 policy INTEGER NOT NULL REFERENCES policy,
 CHECK ((predicate IS NULL)=(fields IS NULL))
);
CREATE VIEW import_candidates AS
 SELECT p.*,i.area,i.destination,i.endpoint,l.protocol,e.url evidence,r.url rights
 FROM proposal p JOIN inventory i USING(method) JOIN loader_assessments l USING(method)
 JOIN verification_history h ON h.id=p.verification AND h.method=p.method
 JOIN evidence e ON e.id=h.source JOIN method_policy mp ON mp.method=p.method AND mp.policy=p.policy
 JOIN policy t ON t.id=p.policy JOIN evidence r ON r.id=t.source
 WHERE i.compatibility in ('existing','configuration') AND h.result='sample'
 AND i.endpoint LIKE 'https://%' AND i.destination IS NOT NULL
 AND i.access IN ('FREE_DOWNLOAD','FREE_API') AND i.terms=p.license AND l.feasibility='SEMI_AUTOMATED'
 AND mp.id=(SELECT max(id) FROM method_policy WHERE method=p.method)
 AND h.id=(SELECT id FROM verification_history WHERE method=p.method ORDER BY checked DESC,id DESC LIMIT 1)
 AND NOT EXISTS (SELECT 1 FROM permissions x WHERE x.policy=p.policy AND
   (x.decision='PROHIBITED' OR (x.dimension IN ('internal_commercial','employees','database_storage','qgis') AND x.decision='UNKNOWN')));
PRAGMA user_version=3;
