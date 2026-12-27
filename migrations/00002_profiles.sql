-- +goose Up
-- Sous-ensemble IAM nécessaire à la lecture des sessions. Aucune identité
-- ni preuve de démonstration n'est provisionnée par la migration.
CREATE TABLE studysen.users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email_verified_at timestamptz NOT NULL,
    pseudonym varchar(64) COLLATE "C" CHECK (pseudonym ~ '^[A-Za-z0-9][A-Za-z0-9._-]*$'),
    pseudonym_key text COLLATE "C" GENERATED ALWAYS AS (lower(pseudonym)) STORED CONSTRAINT users_pseudonym_unique UNIQUE,
    security_version bigint NOT NULL DEFAULT 1 CHECK (security_version > 0),
    suspended_at timestamptz
);

-- +goose StatementBegin
CREATE FUNCTION studysen.immutable_user_id() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'Identifiant de compte immuable';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER immutable_user_id BEFORE UPDATE OF id ON studysen.users
    FOR EACH ROW WHEN (OLD.id IS DISTINCT FROM NEW.id) EXECUTE FUNCTION studysen.immutable_user_id();

CREATE TABLE studysen.sessions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES studysen.users ON DELETE CASCADE,
    access_hash bytea NOT NULL UNIQUE CHECK (octet_length(access_hash) = 32),
    security_version bigint NOT NULL CHECK (security_version > 0),
    authenticated_at timestamptz NOT NULL,
    access_expires_at timestamptz NOT NULL,
    idle_expires_at timestamptz NOT NULL,
    absolute_expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    CHECK (authenticated_at < access_expires_at AND access_expires_at <= absolute_expires_at),
    CHECK (authenticated_at < idle_expires_at AND idle_expires_at <= absolute_expires_at)
);
CREATE INDEX sessions_owner ON studysen.sessions (user_id);

CREATE TABLE studysen.campuses (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name varchar(100) NOT NULL UNIQUE CHECK (btrim(name) <> '')
);

CREATE TABLE studysen.promotions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    campus_id uuid NOT NULL REFERENCES studysen.campuses,
    name varchar(100) NOT NULL CHECK (btrim(name) <> ''),
    UNIQUE (campus_id, name),
    UNIQUE (campus_id, id)
);

CREATE TABLE studysen.profiles (
    user_id uuid PRIMARY KEY REFERENCES studysen.users ON DELETE CASCADE,
    first_name varchar(80) NOT NULL CHECK (btrim(first_name) <> '' AND first_name !~ '[[:cntrl:]]'),
    last_name varchar(80) NOT NULL CHECK (btrim(last_name) <> '' AND last_name !~ '[[:cntrl:]]'),
    avatar text NOT NULL DEFAULT '' CHECK (avatar IN ('', '🌱', '🦊', '🐳', '🦉', '🌙', '🌻')),
    bio varchar(500) NOT NULL DEFAULT '',
    visible boolean NOT NULL DEFAULT true,
    show_name boolean NOT NULL DEFAULT false,
    show_promotion boolean NOT NULL DEFAULT false
);

-- Une seule fenêtre par titulaire, commune à tous ses appareils.
CREATE TABLE studysen.profile_quota (
    user_id uuid PRIMARY KEY REFERENCES studysen.users ON DELETE CASCADE,
    started_at timestamptz NOT NULL,
    attempts integer NOT NULL CHECK (attempts > 0)
);

CREATE TABLE studysen.affiliation_requests (
    user_id uuid PRIMARY KEY REFERENCES studysen.users ON DELETE CASCADE,
    request_id uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    campus_id uuid NOT NULL,
    promotion_id uuid NOT NULL,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    FOREIGN KEY (campus_id, promotion_id) REFERENCES studysen.promotions (campus_id, id)
);

-- Le pilote possède une seule source d'attestations fictives indépendante.
CREATE TABLE studysen.student_identities (
    user_id uuid PRIMARY KEY REFERENCES studysen.users ON DELETE CASCADE,
    subject_id uuid NOT NULL UNIQUE,
    campus_id uuid NOT NULL,
    promotion_id uuid NOT NULL,
    verified_at timestamptz NOT NULL,
    valid_until timestamptz NOT NULL CHECK (valid_until > verified_at AND isfinite(valid_until)),
    revoked_at timestamptz,
    FOREIGN KEY (campus_id, promotion_id) REFERENCES studysen.promotions (campus_id, id)
);
CREATE INDEX identities_campus ON studysen.student_identities (campus_id, user_id);
CREATE VIEW studysen.active_affiliations AS
    SELECT user_id, campus_id, promotion_id, valid_until
    FROM studysen.student_identities
    WHERE revoked_at IS NULL AND verified_at <= statement_timestamp() AND valid_until > statement_timestamp();

-- Les références opaques de l'audit survivent à la suppression du compte.
CREATE TABLE studysen.security_audit_events (
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    actor_id uuid NOT NULL,
    user_id uuid NOT NULL,
    action text NOT NULL CHECK (action IN ('profile.updated', 'account.deactivated', 'account.deleted',
        'affiliation.approved', 'affiliation.rejected')),
    request_id text NOT NULL CHECK (length(request_id) BETWEEN 26 AND 64)
);

ALTER TABLE studysen.security_audit_events ENABLE ROW LEVEL SECURITY;
CREATE POLICY personal_actions ON studysen.security_audit_events FOR INSERT TO studysen_api
    WITH CHECK (actor_id = user_id AND action IN ('profile.updated', 'account.deactivated', 'account.deleted'));

-- L'opérateur compare la demande à une preuve indépendante. Un ancien
-- identifiant de demande ou un changement de titulaire ne peut être rejoué.
-- +goose StatementBegin
CREATE FUNCTION studysen.review_affiliation(
    reviewer uuid, target uuid, request uuid, subject uuid, campus uuid, promotion uuid,
    expires timestamptz, approve boolean
) RETURNS void LANGUAGE plpgsql SECURITY INVOKER AS $$
BEGIN
    PERFORM 1 FROM studysen.users WHERE id = target AND suspended_at IS NULL FOR UPDATE;
    IF NOT FOUND OR reviewer = target OR approve IS NULL THEN
        RAISE EXCEPTION 'Titulaire ou décision invalide';
    END IF;
    UPDATE studysen.affiliation_requests
    SET status = CASE WHEN approve THEN 'approved' ELSE 'rejected' END
    WHERE user_id = target AND request_id = request AND status = 'pending'
      AND campus_id = campus AND promotion_id = promotion;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Demande absente ou obsolète';
    END IF;
    IF approve THEN
        INSERT INTO studysen.student_identities AS current_identity
            (user_id, subject_id, campus_id, promotion_id, verified_at, valid_until)
        VALUES (target, subject, campus, promotion, clock_timestamp(), expires)
        ON CONFLICT (user_id) DO UPDATE SET
            campus_id = excluded.campus_id, promotion_id = excluded.promotion_id,
            verified_at = excluded.verified_at, valid_until = excluded.valid_until, revoked_at = NULL
        WHERE current_identity.subject_id = excluded.subject_id;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Identité incompatible';
        END IF;
    END IF;
    INSERT INTO studysen.security_audit_events (actor_id, user_id, action, request_id)
    VALUES (reviewer, target, CASE WHEN approve THEN 'affiliation.approved' ELSE 'affiliation.rejected' END, request);
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION studysen.review_affiliation FROM PUBLIC;

GRANT SELECT, DELETE, UPDATE (pseudonym, security_version, suspended_at) ON studysen.users TO studysen_api;
GRANT SELECT, UPDATE (revoked_at) ON studysen.sessions TO studysen_api;
GRANT SELECT ON studysen.campuses, studysen.promotions, studysen.active_affiliations TO studysen_api;
GRANT SELECT, INSERT, UPDATE (first_name, last_name, avatar, bio, visible, show_name, show_promotion)
    ON studysen.profiles TO studysen_api;
GRANT SELECT, INSERT, UPDATE (started_at, attempts) ON studysen.profile_quota TO studysen_api;
GRANT SELECT, INSERT (user_id, campus_id, promotion_id), DELETE ON studysen.affiliation_requests TO studysen_api;
GRANT INSERT (actor_id, user_id, action, request_id) ON studysen.security_audit_events TO studysen_api;

-- +goose Down
LOCK TABLE studysen.users, studysen.campuses, studysen.security_audit_events IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM studysen.users) OR EXISTS (SELECT FROM studysen.campuses)
       OR EXISTS (SELECT FROM studysen.security_audit_events) THEN
        RAISE EXCEPTION 'Retour destructif interdit sur des données existantes';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP FUNCTION studysen.review_affiliation;
DROP VIEW studysen.active_affiliations;
DROP TABLE studysen.security_audit_events, studysen.student_identities, studysen.affiliation_requests,
    studysen.profile_quota, studysen.profiles, studysen.promotions, studysen.campuses, studysen.sessions, studysen.users;
DROP FUNCTION studysen.immutable_user_id;
