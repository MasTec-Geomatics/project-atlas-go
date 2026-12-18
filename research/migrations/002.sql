CREATE TABLE atlas_sources(legacy_id INTEGER PRIMARY KEY,method INTEGER UNIQUE NOT NULL REFERENCES access_methods,layer TEXT NOT NULL,adapter TEXT,format TEXT,config TEXT NOT NULL CHECK(json_valid(config)),fixture TEXT,remaining TEXT);
CREATE TABLE assessment(method INTEGER PRIMARY KEY REFERENCES access_methods,destination TEXT,compatibility TEXT NOT NULL CHECK(compatibility IN ('existing','configuration','enhancement','new','manual','display','restricted','unresolved')),requirements TEXT NOT NULL,origin TEXT NOT NULL);
CREATE TABLE local_routes(area TEXT REFERENCES localities,topic TEXT,method INTEGER REFERENCES access_methods,PRIMARY KEY(area,topic,method),FOREIGN KEY(area,topic) REFERENCES research_status);
CREATE TABLE comparison(legacy_id INTEGER REFERENCES atlas_sources, state TEXT REFERENCES jurisdictions,method INTEGER REFERENCES access_methods,limitation TEXT NOT NULL,PRIMARY KEY(legacy_id,state));
CREATE VIEW inventory AS
 SELECT d.id dataset,a.id method,c.area,d.owner,d.title,d.priority,t.category,a.provider,a.access,a.endpoint,l.terms,
 h.checked,h.result,e.url,h.observation,x.destination,x.compatibility,x.requirements,x.origin
 FROM datasets d JOIN dataset_coverage c ON c.dataset=d.id JOIN dataset_categories t ON t.dataset=d.id
 JOIN access_methods a ON a.dataset=d.id JOIN licenses l ON l.id=a.license JOIN assessment x ON x.method=a.id
 JOIN verification_history h ON h.id=(SELECT id FROM verification_history WHERE method=a.id ORDER BY checked DESC,(result<>'historical') DESC,id DESC LIMIT 1)
 JOIN evidence e ON h.source=e.id;
CREATE VIEW federal AS SELECT * FROM inventory WHERE area='US';
CREATE VIEW texas AS SELECT * FROM inventory WHERE area='TX';
CREATE VIEW mississippi AS SELECT * FROM inventory WHERE area='MS' OR area IN (SELECT id FROM jurisdictions WHERE parent='MS');
CREATE VIEW source_history AS SELECT h.*,e.url,e.accessed FROM verification_history h JOIN evidence e ON h.source=e.id;
CREATE VIEW technical_checks AS SELECT a.*,l.feasibility,l.protocol,l.crs,l.page_limit,l.pagination,l.authentication,l.rate_limit,l.strategy,e.layer_name,e.cap,e.pagination supports_paging,e.wkid,e.formats,e.last_edit,e.credit,e.note,e.source,e.checked FROM assessment a JOIN loader_assessments l USING(method) LEFT JOIN endpoint_checks e USING(method);
CREATE VIEW rights_matrix AS SELECT m.method,p.*,r.dimension,r.decision,e.url FROM method_policy m JOIN policy p ON m.policy=p.id JOIN permissions r ON r.policy=p.id JOIN evidence e ON e.id=p.source;
CREATE VIEW local_checklist AS SELECT l.*,s.topic,s.status,s.question,(SELECT group_concat(method) FROM (SELECT method FROM local_routes r WHERE r.area=l.area AND r.topic=s.topic ORDER BY method)) methods,e.url roster FROM localities l JOIN research_status s USING(area) JOIN state_rounds b USING(state) JOIN evidence e ON b.source=e.id;
CREATE VIEW gaps AS SELECT * FROM local_checklist WHERE status!='reviewed';
CREATE VIEW mapping AS SELECT s.*,i.area,i.endpoint,i.url FROM atlas_sources s JOIN inventory i USING(method);
CREATE VIEW crosswalk AS SELECT c.*,s.layer,i.title,i.url FROM comparison c JOIN atlas_sources s USING(legacy_id) LEFT JOIN inventory i ON c.method=i.method;
CREATE VIEW review_queue AS SELECT priority,method,title,compatibility,requirements,url FROM inventory;
CREATE VIEW cost_detail AS SELECT a.id method,a.access,p.*,h.source FROM access_methods a LEFT JOIN verification_history h ON h.method=a.id AND h.id IN (SELECT verification FROM pricing) LEFT JOIN pricing p ON p.verification=h.id;
PRAGMA user_version=2;
CREATE TABLE distribution(area TEXT NOT NULL REFERENCES localities,method INTEGER NOT NULL REFERENCES access_methods,vintage TEXT NOT NULL,endpoint TEXT NOT NULL,bytes INTEGER CHECK(bytes>0),source INTEGER NOT NULL REFERENCES evidence,PRIMARY KEY(area,method,vintage));
CREATE VIEW jurisdiction_routes AS SELECT d.*,e.url,e.accessed FROM distribution d JOIN evidence e ON d.source=e.id;
CREATE TABLE field_metadata(method INTEGER REFERENCES access_methods,name TEXT,type TEXT,description TEXT,domain TEXT,PRIMARY KEY(method,name));
