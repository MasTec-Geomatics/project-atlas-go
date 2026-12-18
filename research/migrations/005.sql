-- Link order breaks ties only within the same policy date.
CREATE VIEW current_policy AS
 SELECT mp.method, mp.policy FROM method_policy mp
 WHERE mp.id = (SELECT m.id FROM method_policy m JOIN policy t ON t.id=m.policy
                WHERE m.method=mp.method ORDER BY t.checked DESC,m.id DESC LIMIT 1);

DROP VIEW import_candidates;
CREATE VIEW import_candidates AS
 SELECT p.*,i.area,i.destination,i.endpoint,l.protocol,e.url evidence,r.url rights
 FROM proposal p JOIN inventory i USING(method) JOIN loader_assessments l USING(method)
 JOIN verification_history h ON h.id=p.verification AND h.method=p.method
 JOIN evidence e ON e.id=h.source JOIN current_policy mp ON mp.method=p.method AND mp.policy=p.policy
 JOIN policy t ON t.id=p.policy JOIN evidence r ON r.id=t.source
 WHERE i.compatibility in ('existing','configuration') AND h.result='sample'
 AND i.endpoint LIKE 'https://%' AND i.destination IS NOT NULL
 AND i.access IN ('FREE_DOWNLOAD','FREE_API') AND i.terms=p.license AND l.feasibility='SEMI_AUTOMATED'
 AND h.id=(SELECT id FROM verification_history WHERE method=p.method
           ORDER BY checked DESC,(result<>'historical') DESC,id DESC LIMIT 1)
 AND (SELECT count(*) FROM permissions x WHERE x.policy=p.policy)=10
 AND NOT EXISTS (SELECT 1 FROM permissions x WHERE x.policy=p.policy AND
   (x.decision='PROHIBITED' OR (x.dimension IN ('internal_commercial','employees','database_storage','qgis') AND x.decision='UNKNOWN')));

DROP VIEW dispositions;
CREATE VIEW dispositions AS
 SELECT q.state,q.dataset,q.method,i.category,i.area,i.title,q.decision,q.reason,q.checked,
 i.destination,i.provider,i.endpoint,i.url evidence,p.url rights,q.substitute,
 s.title substitute_title,s.url substitute_url
 FROM qualification q JOIN inventory i ON i.method=q.method AND i.dataset=q.dataset
 JOIN current_policy mp ON mp.method=q.method
 JOIN policy t ON t.id=mp.policy JOIN evidence p ON p.id=t.source
 LEFT JOIN inventory s ON s.method=q.substitute;
PRAGMA user_version=5;
