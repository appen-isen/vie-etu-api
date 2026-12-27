-- +goose Up
CREATE SCHEMA studysen;
REVOKE ALL ON SCHEMA studysen FROM PUBLIC;
GRANT USAGE ON SCHEMA studysen TO studysen_api;

-- +goose Down
-- RESTRICT interdit de supprimer des objets métier par cascade.
DROP SCHEMA studysen RESTRICT;
