-- name: LoadCounts :many
SELECT status, count(*) AS total
FROM atlas_etl.executions
GROUP BY status;
