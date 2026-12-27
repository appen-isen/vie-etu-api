-- +goose Up
-- Annuaire des clubs et demandes d'adhésion du pilote. Les clubs et les
-- équipes sont provisionnés par un opérateur ; aucune identité de démonstration
-- n'est créée ici.
CREATE TABLE studysen.clubs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name varchar(100) NOT NULL UNIQUE CHECK (btrim(name) <> ''),
    logo text NOT NULL DEFAULT '' CHECK (logo IN ('', '🌱', '🦊', '🐳', '🦉', '🌙', '🌻')),
    description varchar(1000) NOT NULL DEFAULT '',
    activity varchar(200) NOT NULL DEFAULT '',
    campus_id uuid NOT NULL REFERENCES studysen.campuses
);
CREATE INDEX clubs_campus ON studysen.clubs (campus_id);

-- Le staff et les adhérents partagent la même table : le rôle distingue
-- l'équipe officielle des simples membres.
CREATE TABLE studysen.club_members (
    club_id uuid NOT NULL REFERENCES studysen.clubs ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES studysen.users ON DELETE CASCADE,
    role text NOT NULL CHECK (role IN ('president', 'vice_president', 'manager', 'member')),
    joined_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (club_id, user_id)
);
CREATE INDEX club_members_user ON studysen.club_members (user_id);

-- Une demande ouverte par couple club/étudiant. Les états closed conservent
-- l'historique ; une nouvelle demande reste possible après refus ou retrait.
CREATE TABLE studysen.membership_requests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    club_id uuid NOT NULL REFERENCES studysen.clubs,
    user_id uuid NOT NULL REFERENCES studysen.users ON DELETE CASCADE,
    message varchar(500) NOT NULL DEFAULT '',
    note varchar(500) NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'info_requested', 'accepted', 'refused', 'withdrawn')),
    decided_by uuid REFERENCES studysen.users,
    decided_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK ((status IN ('info_requested', 'accepted', 'refused')) = (decided_at IS NOT NULL)),
    CHECK ((decided_at IS NULL) = (decided_by IS NULL)),
    CHECK (status NOT IN ('refused', 'info_requested') OR btrim(note) <> '')
);
CREATE UNIQUE INDEX membership_open ON studysen.membership_requests (club_id, user_id)
    WHERE status IN ('pending', 'info_requested');
CREATE INDEX membership_owner ON studysen.membership_requests (user_id, created_at DESC);
CREATE INDEX membership_club ON studysen.membership_requests (club_id, created_at DESC);

GRANT SELECT ON studysen.clubs TO studysen_api;
GRANT SELECT, INSERT ON studysen.club_members TO studysen_api;
GRANT SELECT, INSERT, UPDATE (message, note, status, decided_by, decided_at)
    ON studysen.membership_requests TO studysen_api;

-- +goose Down
LOCK TABLE studysen.membership_requests, studysen.club_members, studysen.clubs IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM studysen.membership_requests)
       OR EXISTS (SELECT FROM studysen.club_members)
       OR EXISTS (SELECT FROM studysen.clubs) THEN
        RAISE EXCEPTION 'Retour destructif interdit sur des données existantes';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP TABLE studysen.membership_requests, studysen.club_members, studysen.clubs;
