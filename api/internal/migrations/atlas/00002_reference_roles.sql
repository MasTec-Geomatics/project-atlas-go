-- +goose Up
CREATE SCHEMA atlas_auth;
REVOKE ALL ON SCHEMA atlas_auth FROM PUBLIC;

CREATE TABLE atlas_auth.reference_roles (
    issuer text NOT NULL CHECK (btrim(issuer) <> ''),
    subject text NOT NULL CHECK (btrim(subject) <> ''),
    role text NOT NULL CHECK (role IN ('viewer', 'operator', 'maintainer', 'admin')),
    granted_at timestamptz NOT NULL DEFAULT now(),
    granted_by text NOT NULL CHECK (btrim(granted_by) <> ''),
    PRIMARY KEY (issuer, subject, role)
);
