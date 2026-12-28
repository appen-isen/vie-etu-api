-- +goose Up
-- Rôles contextualisés : rôles de bureau des clubs et du BDE, mandats
-- limités dans le temps, BDE unique par campus, référentiel des campus géré
-- par l'administrateur global.

-- « manager » devient « activity_manager » (encadrement des activités et
-- suivi des heures). Les autres rôles de bureau sont ajoutés.
ALTER TABLE studysen.club_members DROP CONSTRAINT club_members_role_check;
UPDATE studysen.club_members SET role = 'activity_manager' WHERE role = 'manager';
ALTER TABLE studysen.club_members
    ADD CONSTRAINT club_members_role_check CHECK (role IN ('president', 'vice_president', 'secretary', 'treasurer',
        'communication_manager', 'event_manager', 'activity_manager', 'member')),
    -- Un mandat de bureau peut avoir une échéance : passé ce délai, la personne
    -- reste membre sans aucun droit de bureau. La présidence se transmet et
    -- n'expire pas : un club n'est jamais sans président.
    ADD COLUMN mandate_ends_at timestamptz,
    ADD CONSTRAINT mandate_scope CHECK (mandate_ends_at IS NULL OR role NOT IN ('president', 'member'));

ALTER TABLE studysen.clubs
    ADD COLUMN kind text NOT NULL DEFAULT 'club' CHECK (kind IN ('club', 'bde'));
CREATE UNIQUE INDEX campus_single_bde ON studysen.clubs (campus_id) WHERE kind = 'bde' AND deactivated_at IS NULL;
-- Le responsable d'activité n'existe pas au BDE.
-- +goose StatementBegin
CREATE FUNCTION studysen.bde_roles() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.role = 'activity_manager' AND EXISTS (SELECT FROM studysen.clubs WHERE id = NEW.club_id AND kind = 'bde') THEN
        RAISE EXCEPTION 'Rôle absent du BDE';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER bde_roles BEFORE INSERT OR UPDATE OF role ON studysen.club_members
    FOR EACH ROW EXECUTE FUNCTION studysen.bde_roles();

ALTER TABLE studysen.club_integration_requests
    ADD COLUMN kind text NOT NULL DEFAULT 'club' CHECK (kind IN ('club', 'bde'));
CREATE UNIQUE INDEX integration_open_bde ON studysen.club_integration_requests (campus_id)
    WHERE kind = 'bde' AND status = 'pending';

ALTER TABLE studysen.platform_events DROP CONSTRAINT platform_events_action_check,
    ADD CONSTRAINT platform_events_action_check CHECK (action IN ('integration.requested', 'integration.withdrawn',
        'integration.accepted', 'integration.refused', 'club.deactivated', 'club.reactivated', 'admin.transferred',
        'campus.created', 'promotion.created'));

GRANT UPDATE (mandate_ends_at) ON studysen.club_members TO studysen_api;
GRANT INSERT (kind) ON studysen.clubs, studysen.club_integration_requests TO studysen_api;
GRANT INSERT (name) ON studysen.campuses TO studysen_api;
GRANT INSERT (campus_id, name) ON studysen.promotions TO studysen_api;

-- +goose Down
LOCK TABLE studysen.club_members, studysen.clubs, studysen.club_integration_requests,
    studysen.platform_events IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM studysen.club_members WHERE role NOT IN ('president', 'vice_president', 'activity_manager', 'member')
               OR mandate_ends_at IS NOT NULL)
       OR EXISTS (SELECT FROM studysen.clubs WHERE kind = 'bde')
       OR EXISTS (SELECT FROM studysen.club_integration_requests WHERE kind = 'bde')
       OR EXISTS (SELECT FROM studysen.platform_events WHERE action IN ('campus.created', 'promotion.created')) THEN
        RAISE EXCEPTION 'Retour destructif interdit sur des données existantes';
    END IF;
END;
$$;
-- +goose StatementEnd
REVOKE INSERT (name) ON studysen.campuses FROM studysen_api;
REVOKE INSERT (campus_id, name) ON studysen.promotions FROM studysen_api;
REVOKE INSERT (kind) ON studysen.clubs, studysen.club_integration_requests FROM studysen_api;
REVOKE UPDATE (mandate_ends_at) ON studysen.club_members FROM studysen_api;
ALTER TABLE studysen.platform_events DROP CONSTRAINT platform_events_action_check,
    ADD CONSTRAINT platform_events_action_check CHECK (action IN ('integration.requested', 'integration.withdrawn',
        'integration.accepted', 'integration.refused', 'club.deactivated', 'club.reactivated', 'admin.transferred'));
DROP INDEX studysen.integration_open_bde;
ALTER TABLE studysen.club_integration_requests DROP COLUMN kind;
DROP TRIGGER bde_roles ON studysen.club_members;
DROP FUNCTION studysen.bde_roles;
DROP INDEX studysen.campus_single_bde;
ALTER TABLE studysen.clubs DROP COLUMN kind;
ALTER TABLE studysen.club_members DROP CONSTRAINT mandate_scope, DROP CONSTRAINT club_members_role_check,
    DROP COLUMN mandate_ends_at;
UPDATE studysen.club_members SET role = 'manager' WHERE role = 'activity_manager';
ALTER TABLE studysen.club_members ADD CONSTRAINT club_members_role_check
    CHECK (role IN ('president', 'vice_president', 'manager', 'member'));
