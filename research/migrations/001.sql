PRAGMA foreign_keys=ON;
CREATE TABLE evidence(id INTEGER PRIMARY KEY,url TEXT NOT NULL UNIQUE CHECK(url LIKE 'http%://%'),accessed TEXT NOT NULL);
CREATE TABLE jurisdictions(id TEXT PRIMARY KEY,kind TEXT NOT NULL CHECK(kind IN ('country','state','county','city')),parent REFERENCES jurisdictions);
CREATE TABLE regions(name TEXT PRIMARY KEY);
CREATE TABLE region_jurisdictions(region REFERENCES regions,county PRIMARY KEY REFERENCES jurisdictions,source NOT NULL REFERENCES evidence);
CREATE TABLE organizations(name TEXT PRIMARY KEY);
CREATE TABLE categories(name TEXT PRIMARY KEY);
CREATE TABLE datasets(id INTEGER PRIMARY KEY,owner TEXT NOT NULL REFERENCES organizations,title TEXT NOT NULL CHECK(length(title)>0),priority TEXT NOT NULL CHECK(priority IN ('P0','P1','P2','P3')),UNIQUE(owner,title));
CREATE TABLE dataset_categories(dataset REFERENCES datasets,category REFERENCES categories,PRIMARY KEY(dataset,category));
CREATE TABLE dataset_coverage(dataset REFERENCES datasets,area REFERENCES jurisdictions,PRIMARY KEY(dataset,area));
CREATE TABLE licenses(id INTEGER PRIMARY KEY,terms TEXT NOT NULL UNIQUE);
CREATE TABLE access_methods(id INTEGER PRIMARY KEY,dataset INTEGER NOT NULL REFERENCES datasets,provider TEXT NOT NULL REFERENCES organizations,access TEXT NOT NULL CHECK(access IN ('FREE_DOWNLOAD','FREE_API','FREE_REGISTRATION','FREE_ON_REQUEST','VIEW_ONLY','PAID_ONE_TIME','PAID_RECURRING','PAID_ON_REQUEST','RESTRICTED','UNAVAILABLE','UNKNOWN')),endpoint TEXT NOT NULL,license NOT NULL REFERENCES licenses,UNIQUE(dataset,provider,endpoint,access));
CREATE TABLE verification_history(id INTEGER PRIMARY KEY,method NOT NULL REFERENCES access_methods,source NOT NULL REFERENCES evidence,checked TEXT NOT NULL,result TEXT NOT NULL CHECK(result IN ('documented','metadata','unresolved','failed','historical','sample','full')),observation TEXT NOT NULL CHECK(length(observation)>5),UNIQUE(method,source,checked,observation));
CREATE TABLE pricing(id INTEGER PRIMARY KEY,verification NOT NULL REFERENCES verification_history,extent REFERENCES jurisdictions,currency TEXT,amount_text TEXT,basis TEXT NOT NULL,contact TEXT,renewal TEXT);
CREATE TABLE loader_assessments(method PRIMARY KEY REFERENCES access_methods,feasibility TEXT NOT NULL CHECK(feasibility IN ('AUTOMATED','AUTOMATED_WITH_AUTH','SEMI_AUTOMATED','MANUAL','DISPLAY_ONLY','NOT_PERMITTED','UNKNOWN')),protocol TEXT,crs TEXT,page_limit INTEGER,pagination TEXT,authentication TEXT,rate_limit TEXT,strategy TEXT NOT NULL);
CREATE TABLE alternatives(original REFERENCES datasets,substitute REFERENCES datasets,limitations TEXT NOT NULL,PRIMARY KEY(original,substitute),CHECK(original<>substitute));
CREATE TABLE research_status(area REFERENCES jurisdictions,topic TEXT,status TEXT NOT NULL CHECK(status IN ('open','partial','reviewed')),question TEXT NOT NULL,PRIMARY KEY(area,topic));
CREATE TABLE endpoint_checks(
 id INTEGER PRIMARY KEY, method INTEGER NOT NULL REFERENCES access_methods,
 source INTEGER NOT NULL REFERENCES evidence, checked TEXT NOT NULL,
 result TEXT NOT NULL CHECK(result IN ('directory','sample','inconclusive')),
 layer_name TEXT, cap INTEGER, pagination TEXT CHECK(pagination IN ('true','false')), wkid TEXT,
 formats TEXT, last_edit TEXT, credit TEXT, note TEXT NOT NULL,
 UNIQUE(method,source,checked,result));
CREATE TABLE policy(
 id INTEGER PRIMARY KEY, source INTEGER NOT NULL REFERENCES evidence, checked TEXT NOT NULL,
 rationale TEXT NOT NULL, UNIQUE(source,checked,rationale));
CREATE TABLE permissions(
 policy INTEGER NOT NULL REFERENCES policy,
 dimension TEXT NOT NULL CHECK(dimension IN ('internal_commercial','automation','database_storage','employees','qgis','derivatives','retention','client_work','redistribution','attribution')),
 decision TEXT NOT NULL CHECK(decision IN ('UNKNOWN','PERMITTED','CONDITIONAL','PROHIBITED','REQUIRED','REQUESTED','NOT_REQUIRED')),
 PRIMARY KEY(policy,dimension),
 CHECK(dimension='attribution' OR decision NOT IN ('REQUIRED','REQUESTED','NOT_REQUIRED')));
CREATE TABLE method_policy(
 id INTEGER PRIMARY KEY, method INTEGER NOT NULL REFERENCES access_methods, policy INTEGER NOT NULL REFERENCES policy, UNIQUE(method,policy));
CREATE TABLE state_rounds(state TEXT PRIMARY KEY REFERENCES jurisdictions,expected_localities INTEGER NOT NULL CHECK(expected_localities>0),source INTEGER NOT NULL REFERENCES evidence,checked TEXT NOT NULL);
CREATE TABLE localities(area TEXT PRIMARY KEY REFERENCES jurisdictions,state TEXT NOT NULL REFERENCES state_rounds,geoid TEXT UNIQUE NOT NULL CHECK(length(geoid)=5),name TEXT NOT NULL);
