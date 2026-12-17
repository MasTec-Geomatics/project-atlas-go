-- +goose Up
CREATE SCHEMA atlas_iam_jobs;
REVOKE ALL ON SCHEMA atlas_iam_jobs FROM PUBLIC;
