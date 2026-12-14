-- +goose Up
UPDATE atlas_etl.providers
SET request_policy = request_policy || '{"wfs_shorthand_bbox":true}'::jsonb
WHERE name = 'sdmdataaccess.sc.egov.usda.gov'
  AND request_policy->'allowed_hosts' = '["sdmdataaccess.sc.egov.usda.gov"]'::jsonb
  AND NOT (request_policy ? 'wfs_shorthand_bbox');
