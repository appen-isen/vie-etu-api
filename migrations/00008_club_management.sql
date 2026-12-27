-- +goose Up
-- Gestion d'un club par son président : fiche, rôles de l'équipe, retraits
-- et transmission de la présidence. Réactivation par l'administrateur global.

-- Un seul président par club, garanti par la base.
CREATE UNIQUE INDEX club_single_president ON studysen.club_members (club_id) WHERE role = 'president';

-- Journal en ajout seul des changements de fiche et d'équipe.
CREATE TABLE studysen.club_events (
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    actor_id uuid NOT NULL,
    club_id uuid NOT NULL REFERENCES studysen.clubs,
    subject_id uuid,
    action text NOT NULL CHECK (action IN ('club.updated', 'member.role_changed', 'member.removed',
        'member.left', 'presidency.transferred')),
    note varchar(500) NOT NULL DEFAULT '',
    request_id text NOT NULL CHECK (length(request_id) BETWEEN 26 AND 64)
);
CREATE INDEX club_events_club ON studysen.club_events (club_id, occurred_at);

ALTER TABLE studysen.platform_events DROP CONSTRAINT platform_events_action_check,
    ADD CONSTRAINT platform_events_action_check CHECK (action IN ('integration.requested', 'integration.withdrawn',
        'integration.accepted', 'integration.refused', 'club.deactivated', 'club.reactivated', 'admin.transferred'));

GRANT UPDATE (logo, description, activity) ON studysen.clubs TO studysen_api;
GRANT UPDATE (role), DELETE ON studysen.club_members TO studysen_api;
GRANT SELECT, INSERT ON studysen.club_events TO studysen_api;

-- +goose Down
LOCK TABLE studysen.club_events, studysen.platform_events IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM studysen.club_events)
       OR EXISTS (SELECT FROM studysen.platform_events WHERE action = 'club.reactivated') THEN
        RAISE EXCEPTION 'Retour destructif interdit sur des données existantes';
    END IF;
END;
$$;
-- +goose StatementEnd
REVOKE UPDATE (logo, description, activity) ON studysen.clubs FROM studysen_api;
REVOKE UPDATE (role), DELETE ON studysen.club_members FROM studysen_api;
ALTER TABLE studysen.platform_events DROP CONSTRAINT platform_events_action_check,
    ADD CONSTRAINT platform_events_action_check CHECK (action IN ('integration.requested', 'integration.withdrawn',
        'integration.accepted', 'integration.refused', 'club.deactivated', 'admin.transferred'));
DROP TABLE studysen.club_events;
DROP INDEX studysen.club_single_president;
