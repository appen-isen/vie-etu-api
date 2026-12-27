-- +goose Up
-- Émission de sessions par l'API : une famille par connexion, un jeton
-- d'accès court et un jeton de renouvellement à rotation. Seules les
-- empreintes SHA-256 sont stockées.
ALTER TABLE studysen.sessions
    ADD COLUMN method text CHECK (method IN ('otp', 'link')),
    ADD COLUMN last_active_at timestamptz,
    ADD COLUMN revocation_reason text
        CHECK (revocation_reason IN ('logout', 'logout_all', 'refresh_reuse')),
    ADD CONSTRAINT revocation_reason_requires_revocation
        CHECK (revocation_reason IS NULL OR revoked_at IS NOT NULL);
CREATE INDEX sessions_active ON studysen.sessions (user_id, last_active_at DESC) WHERE revoked_at IS NULL;

-- Chaque génération est conservée jusqu'à la fin de la famille : présenter
-- une génération consommée prouve un rejeu et révoque toute la session.
CREATE TABLE studysen.session_refresh_tokens (
    session_id uuid NOT NULL REFERENCES studysen.sessions ON DELETE CASCADE,
    generation integer NOT NULL CHECK (generation > 0),
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    issued_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    consumed_at timestamptz,
    PRIMARY KEY (session_id, generation)
);
CREATE UNIQUE INDEX refresh_current ON studysen.session_refresh_tokens (session_id) WHERE consumed_at IS NULL;

ALTER TABLE studysen.security_audit_events
    DROP CONSTRAINT audit_event_kind,
    ADD CONSTRAINT audit_event_kind CHECK (
        (action IN ('profile.updated','account.deactivated','account.deleted','affiliation.approved','affiliation.rejected')
            AND actor_id IS NOT NULL AND user_id IS NOT NULL AND challenge_id IS NULL)
        OR (action IN ('email.sent','email.failed','email.rejected')
            AND actor_id IS NULL AND user_id IS NULL AND challenge_id IS NOT NULL)
        OR (action = 'email.verified' AND actor_id IS NOT NULL AND user_id IS NOT NULL
            AND actor_id = user_id AND challenge_id IS NOT NULL)
        OR (action IN ('session.created','session.revoked','session.revoked_all','session.reuse_detected')
            AND actor_id IS NOT NULL AND actor_id = user_id AND challenge_id IS NULL)
    );
CREATE POLICY session_events ON studysen.security_audit_events FOR INSERT TO studysen_api
    WITH CHECK (actor_id = user_id
        AND action IN ('session.created','session.revoked','session.revoked_all','session.reuse_detected'));

GRANT INSERT (user_id, access_hash, security_version, authenticated_at, access_expires_at,
    idle_expires_at, absolute_expires_at, method, last_active_at) ON studysen.sessions TO studysen_api;
GRANT UPDATE (access_hash, access_expires_at, idle_expires_at, last_active_at, revocation_reason)
    ON studysen.sessions TO studysen_api;
GRANT SELECT, INSERT, UPDATE (consumed_at) ON studysen.session_refresh_tokens TO studysen_api;

-- +goose Down
LOCK TABLE studysen.sessions, studysen.session_refresh_tokens, studysen.security_audit_events IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM studysen.session_refresh_tokens)
       OR EXISTS (SELECT FROM studysen.security_audit_events WHERE action LIKE 'session.%') THEN
        RAISE EXCEPTION 'Retour interdit après émission de sessions';
    END IF;
END;
$$;
-- +goose StatementEnd
REVOKE UPDATE (access_hash, access_expires_at, idle_expires_at, last_active_at, revocation_reason)
    ON studysen.sessions FROM studysen_api;
REVOKE INSERT ON studysen.sessions FROM studysen_api;
DROP POLICY session_events ON studysen.security_audit_events;
ALTER TABLE studysen.security_audit_events DROP CONSTRAINT audit_event_kind,
    ADD CONSTRAINT audit_event_kind CHECK (
        (action IN ('profile.updated','account.deactivated','account.deleted','affiliation.approved','affiliation.rejected')
            AND actor_id IS NOT NULL AND user_id IS NOT NULL AND challenge_id IS NULL)
        OR (action IN ('email.sent','email.failed','email.rejected')
            AND actor_id IS NULL AND user_id IS NULL AND challenge_id IS NOT NULL)
        OR (action = 'email.verified' AND actor_id IS NOT NULL AND user_id IS NOT NULL
            AND actor_id = user_id AND challenge_id IS NOT NULL)
    );
DROP TABLE studysen.session_refresh_tokens;
DROP INDEX studysen.sessions_active;
ALTER TABLE studysen.sessions DROP CONSTRAINT revocation_reason_requires_revocation,
    DROP COLUMN revocation_reason, DROP COLUMN last_active_at, DROP COLUMN method;
