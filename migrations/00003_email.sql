-- +goose Up
-- Une seule paire de clés par base de pilote. Ne pas rattacher les comptes
-- antérieurs à des boîtes arbitraires et refuser un changement silencieux.
CREATE TABLE studysen.auth_keyset (
    version smallint PRIMARY KEY CHECK (version = 1),
    fingerprint bytea NOT NULL CHECK (octet_length(fingerprint) = 32)
);
ALTER TABLE studysen.users
    ADD COLUMN email_hmac bytea UNIQUE CHECK (octet_length(email_hmac) = 32),
    ADD COLUMN email_key_version smallint REFERENCES studysen.auth_keyset,
    ADD CONSTRAINT email_binding CHECK ((email_hmac IS NULL) = (email_key_version IS NULL));

CREATE TABLE studysen.auth_challenges (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    purpose text NOT NULL CHECK (purpose IN ('email','continuation')),
    context_hash bytea NOT NULL CHECK (octet_length(context_hash) = 32),
    issued_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL CHECK (expires_at > issued_at AND isfinite(expires_at)),
    consumed_at timestamptz,
    invalidated_at timestamptz,
    email_hmac bytea CHECK (octet_length(email_hmac) = 32),
    key_version smallint REFERENCES studysen.auth_keyset,
    otp_hmac bytea CHECK (octet_length(otp_hmac) = 32),
    otp_expires_at timestamptz,
    failed_attempts smallint NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 5),
    link_hash bytea CHECK (octet_length(link_hash) = 32),
    link_expires_at timestamptz,
    delivered_at timestamptz,
    user_id uuid REFERENCES studysen.users ON DELETE CASCADE,
    security_version bigint CHECK (security_version > 0),
    continuation_hash bytea UNIQUE CHECK (octet_length(continuation_hash) = 32),
    method text CHECK (method IN ('otp','link')),
    CHECK (consumed_at IS NULL OR invalidated_at IS NULL),
    CHECK (failed_attempts < 5 OR invalidated_at IS NOT NULL),
    CHECK (
        (purpose = 'email' AND email_hmac IS NOT NULL AND key_version IS NOT NULL
            AND otp_hmac IS NOT NULL AND link_hash IS NOT NULL
            AND otp_expires_at IS NOT NULL AND link_expires_at IS NOT NULL
            AND otp_expires_at > issued_at AND link_expires_at > issued_at
            AND expires_at = greatest(otp_expires_at,link_expires_at)
            AND user_id IS NULL AND security_version IS NULL AND continuation_hash IS NULL AND method IS NULL
            AND (consumed_at IS NULL OR delivered_at IS NOT NULL))
        OR
        (purpose = 'continuation' AND user_id IS NOT NULL AND security_version IS NOT NULL
            AND continuation_hash IS NOT NULL AND method IS NOT NULL
            AND email_hmac IS NULL AND key_version IS NULL AND otp_hmac IS NULL AND link_hash IS NULL
            AND otp_expires_at IS NULL AND link_expires_at IS NULL AND failed_attempts = 0 AND delivered_at IS NULL)
    )
);
CREATE UNIQUE INDEX one_email_challenge ON studysen.auth_challenges (email_hmac)
    WHERE purpose = 'email' AND consumed_at IS NULL AND invalidated_at IS NULL;
CREATE INDEX email_history ON studysen.auth_challenges (email_hmac, issued_at DESC) WHERE purpose = 'email';
CREATE INDEX continuation_owner ON studysen.auth_challenges (user_id) WHERE purpose = 'continuation';
CREATE INDEX challenge_expiration ON studysen.auth_challenges (expires_at);

CREATE TABLE studysen.auth_rate_limits (
    dimension text NOT NULL CHECK (dimension IN ('send.ip','send.context','send.email',
        'verify.ip','verify.context','verify.email')),
    subject bytea NOT NULL CHECK (octet_length(subject) = 32),
    expires_at timestamptz NOT NULL,
    attempts integer NOT NULL CHECK (attempts > 0),
    PRIMARY KEY (dimension, subject)
);
CREATE INDEX auth_limit_expiration ON studysen.auth_rate_limits (expires_at);

-- Un refus avant identification est lié au défi opaque, jamais à une adresse.
ALTER TABLE studysen.security_audit_events
    DROP CONSTRAINT security_audit_events_action_check,
    ALTER COLUMN actor_id DROP NOT NULL,
    ALTER COLUMN user_id DROP NOT NULL,
    ADD COLUMN challenge_id uuid,
    ADD CONSTRAINT audit_event_kind CHECK (
        (action IN ('profile.updated','account.deactivated','account.deleted','affiliation.approved','affiliation.rejected')
            AND actor_id IS NOT NULL AND user_id IS NOT NULL AND challenge_id IS NULL)
        OR (action IN ('email.sent','email.failed','email.rejected')
            AND actor_id IS NULL AND user_id IS NULL AND challenge_id IS NOT NULL)
        OR (action = 'email.verified' AND actor_id IS NOT NULL AND user_id IS NOT NULL
            AND actor_id = user_id AND challenge_id IS NOT NULL)
    );
CREATE POLICY email_events ON studysen.security_audit_events FOR INSERT TO studysen_api
    WITH CHECK (action IN ('email.sent','email.failed','email.rejected','email.verified'));

-- La suppression ne doit pas laisser une ancienne preuve recréer le compte.
-- +goose StatementBegin
CREATE FUNCTION studysen.revoke_email_proofs() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE studysen.auth_challenges SET invalidated_at = clock_timestamp()
    WHERE (user_id = OLD.id OR email_hmac = OLD.email_hmac)
      AND consumed_at IS NULL AND invalidated_at IS NULL;
    RETURN OLD;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER revoke_email_proofs BEFORE DELETE ON studysen.users
    FOR EACH ROW EXECUTE FUNCTION studysen.revoke_email_proofs();
CREATE TRIGGER revoke_email_on_change AFTER UPDATE OF security_version, suspended_at ON studysen.users
    FOR EACH ROW WHEN (NEW.security_version <> OLD.security_version OR NEW.suspended_at IS DISTINCT FROM OLD.suspended_at)
    EXECUTE FUNCTION studysen.revoke_email_proofs();

GRANT SELECT, INSERT ON studysen.auth_keyset TO studysen_api;
GRANT INSERT (email_hmac, email_key_version, email_verified_at) ON studysen.users TO studysen_api;
GRANT SELECT, INSERT, UPDATE (failed_attempts, consumed_at, invalidated_at, delivered_at)
    ON studysen.auth_challenges TO studysen_api;
GRANT SELECT, INSERT, UPDATE (expires_at, attempts) ON studysen.auth_rate_limits TO studysen_api;
GRANT INSERT (challenge_id) ON studysen.security_audit_events TO studysen_api;

-- +goose Down
LOCK TABLE studysen.users, studysen.auth_keyset, studysen.auth_challenges,
    studysen.auth_rate_limits, studysen.security_audit_events IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM studysen.auth_keyset) OR EXISTS (SELECT FROM studysen.auth_challenges)
        OR EXISTS (SELECT FROM studysen.auth_rate_limits)
        OR EXISTS (SELECT FROM studysen.security_audit_events WHERE challenge_id IS NOT NULL) THEN
        RAISE EXCEPTION 'Retour interdit après activation des preuves e-mail';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP TRIGGER revoke_email_proofs ON studysen.users;
DROP TRIGGER revoke_email_on_change ON studysen.users;
DROP FUNCTION studysen.revoke_email_proofs;
DROP POLICY email_events ON studysen.security_audit_events;
ALTER TABLE studysen.security_audit_events DROP CONSTRAINT audit_event_kind, DROP COLUMN challenge_id,
    ALTER COLUMN actor_id SET NOT NULL, ALTER COLUMN user_id SET NOT NULL,
    ADD CONSTRAINT security_audit_events_action_check CHECK (action IN ('profile.updated','account.deactivated',
        'account.deleted','affiliation.approved','affiliation.rejected'));
REVOKE INSERT (email_verified_at) ON studysen.users FROM studysen_api;
ALTER TABLE studysen.users DROP COLUMN email_hmac, DROP COLUMN email_key_version;
DROP TABLE studysen.auth_rate_limits, studysen.auth_challenges, studysen.auth_keyset;
