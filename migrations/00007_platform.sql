-- +goose Up
-- Administration globale APPEN : un seul mandat actif et nominatif,
-- l'intégration des clubs et leur désactivation. Le premier mandat est
-- attribué par l'opérateur hors API ; les suivants le sont par transfert.
CREATE TABLE studysen.platform_admins (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES studysen.users ON DELETE CASCADE,
    granted_by uuid,
    granted_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    ended_by uuid,
    ended_at timestamptz,
    CHECK ((ended_at IS NULL) = (ended_by IS NULL)),
    CHECK (granted_by IS DISTINCT FROM user_id)
);
CREATE UNIQUE INDEX platform_admin_single ON studysen.platform_admins ((true)) WHERE ended_at IS NULL;

ALTER TABLE studysen.clubs
    ADD COLUMN deactivated_at timestamptz,
    ADD COLUMN deactivated_by uuid,
    ADD COLUMN deactivation_reason varchar(500),
    ADD CONSTRAINT club_deactivation CHECK (
        (deactivated_at IS NULL) = (deactivated_by IS NULL)
        AND (deactivated_at IS NULL) = (deactivation_reason IS NULL)
        AND (deactivation_reason IS NULL OR btrim(deactivation_reason) <> ''));

-- Le campus est celui de l'attestation du demandeur, jamais une saisie.
-- Le demandeur est le responsable de contact ; il devient président si la
-- demande est acceptée. L'administrateur ne décide jamais de sa propre demande.
CREATE TABLE studysen.club_integration_requests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    requester_id uuid NOT NULL REFERENCES studysen.users ON DELETE CASCADE,
    campus_id uuid NOT NULL REFERENCES studysen.campuses,
    name varchar(100) NOT NULL CHECK (btrim(name) <> '' AND name !~ '[[:cntrl:]]'),
    description varchar(1000) NOT NULL DEFAULT '',
    activity varchar(200) NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'accepted', 'refused', 'withdrawn')),
    note varchar(500) NOT NULL DEFAULT '',
    decided_by uuid,
    decided_at timestamptz,
    club_id uuid REFERENCES studysen.clubs,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK ((status IN ('accepted', 'refused')) = (decided_at IS NOT NULL)),
    CHECK ((decided_at IS NULL) = (decided_by IS NULL)),
    CHECK (decided_by <> requester_id),
    CHECK ((status = 'accepted') = (club_id IS NOT NULL)),
    CHECK (status <> 'refused' OR btrim(note) <> '')
);
CREATE UNIQUE INDEX integration_open_name ON studysen.club_integration_requests (lower(name))
    WHERE status = 'pending';
CREATE INDEX integration_owner ON studysen.club_integration_requests (requester_id, created_at DESC);
CREATE INDEX integration_queue ON studysen.club_integration_requests (status, created_at);

-- Journal en ajout seul des décisions de gouvernance globale.
CREATE TABLE studysen.platform_events (
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    actor_id uuid NOT NULL,
    action text NOT NULL CHECK (action IN ('integration.requested', 'integration.withdrawn',
        'integration.accepted', 'integration.refused', 'club.deactivated', 'admin.transferred')),
    resource_id uuid NOT NULL,
    subject_id uuid,
    note varchar(500) NOT NULL DEFAULT '',
    request_id text NOT NULL CHECK (length(request_id) BETWEEN 26 AND 64)
);
CREATE INDEX platform_events_resource ON studysen.platform_events (resource_id, occurred_at);

GRANT SELECT, INSERT (user_id, granted_by), UPDATE (ended_by, ended_at) ON studysen.platform_admins TO studysen_api;
GRANT INSERT (name, description, activity, campus_id), UPDATE (deactivated_at, deactivated_by, deactivation_reason)
    ON studysen.clubs TO studysen_api;
GRANT SELECT, INSERT (requester_id, campus_id, name, description, activity),
    UPDATE (status, note, decided_by, decided_at, club_id) ON studysen.club_integration_requests TO studysen_api;
GRANT SELECT, INSERT ON studysen.platform_events TO studysen_api;

-- +goose Down
LOCK TABLE studysen.platform_events, studysen.club_integration_requests, studysen.platform_admins,
    studysen.clubs IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM studysen.platform_events) OR EXISTS (SELECT FROM studysen.club_integration_requests)
       OR EXISTS (SELECT FROM studysen.platform_admins)
       OR EXISTS (SELECT FROM studysen.clubs WHERE deactivated_at IS NOT NULL) THEN
        RAISE EXCEPTION 'Retour destructif interdit sur des données existantes';
    END IF;
END;
$$;
-- +goose StatementEnd
REVOKE INSERT, UPDATE ON studysen.clubs FROM studysen_api;
DROP TABLE studysen.platform_events, studysen.club_integration_requests, studysen.platform_admins;
ALTER TABLE studysen.clubs DROP CONSTRAINT club_deactivation,
    DROP COLUMN deactivation_reason, DROP COLUMN deactivated_by, DROP COLUMN deactivated_at;
