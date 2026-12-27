-- +goose Up
-- Missions, déclarations d'heures et registre des crédits du pilote. Les agents
-- de l'administration scolaire sont provisionnés par l'opérateur, jamais par
-- l'API. Les identifiants d'acteurs sont des références opaques sans clé
-- étrangère : elles survivent à la suppression du compte, comme l'audit.

-- Rôle métier distinct, limité à un campus. Ni le président APPEN ni le BDE
-- n'en disposent implicitement.
CREATE TABLE studysen.school_agents (
    user_id uuid NOT NULL REFERENCES studysen.users ON DELETE CASCADE,
    campus_id uuid NOT NULL REFERENCES studysen.campuses,
    granted_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    revoked_at timestamptz,
    PRIMARY KEY (user_id, campus_id),
    CHECK (revoked_at IS NULL OR revoked_at >= granted_at)
);

-- Délégation explicite et révocable du droit de prévalidation, accordée par
-- le président du club à un membre de ce club.
CREATE TABLE studysen.hour_validators (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    club_id uuid NOT NULL REFERENCES studysen.clubs,
    user_id uuid NOT NULL REFERENCES studysen.users ON DELETE CASCADE,
    granted_by uuid NOT NULL,
    granted_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    revoked_by uuid,
    revoked_at timestamptz,
    CHECK (granted_by <> user_id),
    CHECK ((revoked_at IS NULL) = (revoked_by IS NULL))
);
CREATE UNIQUE INDEX hour_validator_active ON studysen.hour_validators (club_id, user_id)
    WHERE revoked_at IS NULL;

-- L'appartenance de l'attributaire au club est vérifiée à l'écriture : un
-- départ ultérieur ne doit pas effacer les heures déjà créditées.
CREATE TABLE studysen.missions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    club_id uuid NOT NULL REFERENCES studysen.clubs,
    assignee_id uuid NOT NULL REFERENCES studysen.users ON DELETE CASCADE,
    title varchar(120) NOT NULL CHECK (btrim(title) <> '' AND title !~ '[[:cntrl:]]'),
    description varchar(1000) NOT NULL DEFAULT '',
    reference_minutes integer NOT NULL CHECK (reference_minutes BETWEEN 1 AND 6000),
    assigned_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (id, club_id, assignee_id)
);
CREATE INDEX missions_club ON studysen.missions (club_id, created_at DESC);
CREATE INDEX missions_assignee ON studysen.missions (assignee_id, created_at DESC);

-- Cycle : submitted → prevalidated → approved, avec returned (correction),
-- refused et cancelled. Personne ne révise sa propre déclaration et les deux
-- niveaux de revue sont tenus par des personnes distinctes.
CREATE TABLE studysen.hour_declarations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    mission_id uuid NOT NULL,
    club_id uuid NOT NULL,
    user_id uuid NOT NULL,
    minutes integer NOT NULL CHECK (minutes BETWEEN 1 AND 1440),
    comment varchar(500) NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'submitted'
        CHECK (status IN ('submitted', 'prevalidated', 'approved', 'returned', 'refused', 'cancelled')),
    note varchar(500) NOT NULL DEFAULT '',
    submitted_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    club_reviewed_by uuid,
    club_reviewed_at timestamptz,
    school_reviewed_by uuid,
    school_reviewed_at timestamptz,
    FOREIGN KEY (mission_id, club_id, user_id)
        REFERENCES studysen.missions (id, club_id, assignee_id) ON DELETE CASCADE,
    UNIQUE (id, user_id),
    CHECK (club_reviewed_by <> user_id AND school_reviewed_by <> user_id),
    CHECK (school_reviewed_by <> club_reviewed_by),
    CHECK ((club_reviewed_at IS NULL) = (club_reviewed_by IS NULL)),
    CHECK ((school_reviewed_at IS NULL) = (school_reviewed_by IS NULL)),
    CHECK (status <> 'submitted' OR (club_reviewed_by IS NULL AND school_reviewed_by IS NULL)),
    CHECK (status <> 'prevalidated' OR (club_reviewed_by IS NOT NULL AND school_reviewed_by IS NULL)),
    CHECK (status <> 'approved' OR (club_reviewed_by IS NOT NULL AND school_reviewed_by IS NOT NULL)),
    CHECK (status NOT IN ('returned', 'refused') OR btrim(note) <> '')
);
-- Une seule déclaration vivante par mission : une mission approuvée n'est
-- créditée qu'une fois ; refus et annulation libèrent la mission.
CREATE UNIQUE INDEX declaration_live ON studysen.hour_declarations (mission_id)
    WHERE status NOT IN ('refused', 'cancelled');
CREATE INDEX declarations_owner ON studysen.hour_declarations (user_id, submitted_at DESC);
CREATE INDEX declarations_club ON studysen.hour_declarations (club_id, status, submitted_at DESC);

-- Une déclaration approuvée est figée : toute correction passe par le registre.
-- +goose StatementBegin
CREATE FUNCTION studysen.freeze_approved() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'Déclaration approuvée immuable';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER freeze_approved BEFORE UPDATE ON studysen.hour_declarations
    FOR EACH ROW WHEN (OLD.status = 'approved') EXECUTE FUNCTION studysen.freeze_approved();

-- Registre en ajout seul : un crédit unique par déclaration approuvée, puis
-- des ajustements motivés. Le total acquis est la somme du registre.
CREATE TABLE studysen.hour_ledger (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    declaration_id uuid NOT NULL,
    user_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('credit', 'adjustment')),
    minutes integer NOT NULL CHECK (minutes <> 0 AND minutes BETWEEN -1440 AND 1440),
    reason varchar(500) NOT NULL DEFAULT '',
    actor_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY (declaration_id, user_id)
        REFERENCES studysen.hour_declarations (id, user_id) ON DELETE CASCADE,
    CHECK (kind <> 'credit' OR minutes > 0),
    CHECK (kind <> 'adjustment' OR btrim(reason) <> ''),
    CHECK (actor_id <> user_id)
);
CREATE UNIQUE INDEX ledger_one_credit ON studysen.hour_ledger (declaration_id) WHERE kind = 'credit';
CREATE INDEX ledger_owner ON studysen.hour_ledger (user_id, created_at);

-- Filet de sécurité sous le verrou applicatif : aucun ajustement sans crédit
-- d'une déclaration approuvée, aucun solde négatif par déclaration.
-- +goose StatementBegin
CREATE FUNCTION studysen.ledger_balance() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT FROM studysen.hour_declarations
                   WHERE id = NEW.declaration_id AND status = 'approved') THEN
        RAISE EXCEPTION 'Écriture du registre sans déclaration approuvée';
    END IF;
    IF (SELECT sum(minutes) FROM studysen.hour_ledger WHERE declaration_id = NEW.declaration_id) < 0
       OR (NEW.kind = 'adjustment' AND NOT EXISTS (SELECT FROM studysen.hour_ledger
           WHERE declaration_id = NEW.declaration_id AND kind = 'credit')) THEN
        RAISE EXCEPTION 'Solde du registre incohérent';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER ledger_balance AFTER INSERT ON studysen.hour_ledger
    FOR EACH ROW EXECUTE FUNCTION studysen.ledger_balance();

-- Journal en ajout seul des attributions, transitions, corrections et
-- délégations. Il sert aussi d'historique au titulaire, sans l'acteur.
CREATE TABLE studysen.hour_events (
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    actor_id uuid NOT NULL,
    club_id uuid NOT NULL,
    subject_id uuid NOT NULL,
    resource_id uuid NOT NULL,
    action text NOT NULL CHECK (action IN ('mission.assigned', 'declaration.submitted',
        'declaration.resubmitted', 'declaration.cancelled', 'declaration.prevalidated',
        'declaration.returned', 'declaration.refused', 'declaration.approved',
        'declaration.adjusted', 'validator.granted', 'validator.revoked')),
    note varchar(500) NOT NULL DEFAULT '',
    request_id text NOT NULL CHECK (length(request_id) BETWEEN 26 AND 64)
);
CREATE INDEX hour_events_subject ON studysen.hour_events (subject_id, occurred_at);
CREATE INDEX hour_events_resource ON studysen.hour_events (resource_id, occurred_at);

GRANT SELECT ON studysen.school_agents TO studysen_api;
GRANT SELECT, INSERT, UPDATE (revoked_by, revoked_at) ON studysen.hour_validators TO studysen_api;
GRANT SELECT, INSERT ON studysen.missions TO studysen_api;
GRANT SELECT, INSERT, UPDATE (minutes, comment, status, note, submitted_at, club_reviewed_by,
    club_reviewed_at, school_reviewed_by, school_reviewed_at) ON studysen.hour_declarations TO studysen_api;
GRANT SELECT, INSERT ON studysen.hour_ledger, studysen.hour_events TO studysen_api;

-- +goose Down
LOCK TABLE studysen.hour_events, studysen.hour_ledger, studysen.hour_declarations,
    studysen.missions, studysen.hour_validators, studysen.school_agents IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM studysen.hour_events) OR EXISTS (SELECT FROM studysen.hour_ledger)
       OR EXISTS (SELECT FROM studysen.hour_declarations) OR EXISTS (SELECT FROM studysen.missions)
       OR EXISTS (SELECT FROM studysen.hour_validators) OR EXISTS (SELECT FROM studysen.school_agents) THEN
        RAISE EXCEPTION 'Retour destructif interdit sur des données existantes';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP TABLE studysen.hour_events, studysen.hour_ledger, studysen.hour_declarations,
    studysen.missions, studysen.hour_validators, studysen.school_agents;
DROP FUNCTION studysen.ledger_balance, studysen.freeze_approved;
