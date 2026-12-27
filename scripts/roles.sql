-- Initialisation par l'image PostgreSQL sur un nouveau volume uniquement.
\set ON_ERROR_STOP on
\getenv migrator_password MIGRATOR_PASSWORD
\getenv api_password API_PASSWORD

BEGIN;
CREATE ROLE studysen_migrator LOGIN PASSWORD :'migrator_password';
CREATE ROLE studysen_api LOGIN PASSWORD :'api_password';
\ir database.psql

-- Le journal de version de Goose reste dans public, hors de portée de l'API.
REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE, CREATE ON SCHEMA public TO studysen_migrator;
COMMIT;
