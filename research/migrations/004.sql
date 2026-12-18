-- One decision per dataset and target state. Keep alternate routes in access_methods.
CREATE TABLE qualification(
 state TEXT NOT NULL REFERENCES jurisdictions,
 dataset INTEGER NOT NULL REFERENCES datasets,
 method INTEGER NOT NULL REFERENCES access_methods,
 decision TEXT NOT NULL CHECK(decision IN
 ('ready','federal','alternative','registration','technical','licensing','unsupported','manual','display','unsuitable')),
 reason TEXT NOT NULL CHECK(length(reason)>12),
 substitute INTEGER REFERENCES access_methods,
 checked TEXT NOT NULL,
 PRIMARY KEY(state,dataset),
 CHECK(decision NOT IN ('alternative','federal') OR substitute IS NOT NULL)
);
CREATE TABLE proposal_options(
 method INTEGER PRIMARY KEY REFERENCES proposal,
 clip_to_state INTEGER NOT NULL CHECK(clip_to_state IN (0,1))
);
CREATE VIEW dispositions AS
 SELECT q.state,q.dataset,q.method,i.category,i.area,i.title,q.decision,q.reason,q.checked,
 i.destination,i.provider,i.endpoint,i.url evidence,p.url rights,q.substitute,
 s.title substitute_title,s.url substitute_url
 FROM qualification q JOIN inventory i ON i.method=q.method AND i.dataset=q.dataset
 JOIN method_policy mp ON mp.id=(SELECT max(id) FROM method_policy WHERE method=q.method)
 JOIN policy t ON t.id=mp.policy JOIN evidence p ON p.id=t.source
 LEFT JOIN inventory s ON s.method=q.substitute;
CREATE TABLE broader_coverage(
 state TEXT NOT NULL REFERENCES jurisdictions,
 topic TEXT NOT NULL, method INTEGER NOT NULL REFERENCES access_methods,
 limitation TEXT NOT NULL, PRIMARY KEY(state,topic)
);
CREATE VIEW coverage_context AS
 SELECT c.state,c.geoid,c.name,c.topic,c.status local_status,c.methods local_methods,
 b.method broader_method,i.area broader_scope,i.title,i.url,b.limitation
 FROM local_checklist c JOIN broader_coverage b USING(state,topic)
 JOIN inventory i ON i.method=b.method;
PRAGMA user_version=4;
