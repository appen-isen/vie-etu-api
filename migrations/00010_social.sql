-- +goose Up
-- Réseau social étudiant : publications attribuées à leur véritable auteur,
-- audience explicite et vérifiée, commentaires, réactions, signalements et
-- modération par campus ou par promotion. Aucun média : texte seul.

-- Rôles de campus et de promotion, attribués par l'administrateur global,
-- limités dans le temps et révocables. Le périmètre a toujours une clé étrangère.
CREATE TABLE studysen.scoped_roles (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES studysen.users ON DELETE CASCADE,
    role text NOT NULL CHECK (role IN ('campus_moderator', 'class_moderator', 'class_delegate', 'class_deputy')),
    campus_id uuid NOT NULL REFERENCES studysen.campuses,
    promotion_id uuid,
    granted_by uuid NOT NULL,
    granted_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    ends_at timestamptz,
    revoked_by uuid,
    revoked_at timestamptz,
    FOREIGN KEY (campus_id, promotion_id) REFERENCES studysen.promotions (campus_id, id),
    CHECK ((role = 'campus_moderator') = (promotion_id IS NULL)),
    CHECK (granted_by <> user_id),
    CHECK (ends_at IS NULL OR ends_at > granted_at),
    CHECK ((revoked_at IS NULL) = (revoked_by IS NULL))
);
CREATE UNIQUE INDEX scoped_role_active ON studysen.scoped_roles
    (user_id, role, campus_id, COALESCE(promotion_id, '00000000-0000-0000-0000-000000000000'))
    WHERE revoked_at IS NULL;
CREATE INDEX scoped_roles_user ON studysen.scoped_roles (user_id) WHERE revoked_at IS NULL;

-- posted_by est la personne qui a publié, conservée pour la traçabilité
-- interne même pour un club ou une promotion. author_id n'est renseigné que
-- pour une publication individuelle et suit la suppression du compte.
CREATE TABLE studysen.posts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    author_kind text NOT NULL CHECK (author_kind IN ('student', 'club', 'promotion')),
    author_id uuid REFERENCES studysen.users ON DELETE CASCADE,
    club_id uuid REFERENCES studysen.clubs,
    campus_id uuid NOT NULL REFERENCES studysen.campuses,
    promotion_id uuid,
    posted_by uuid NOT NULL,
    audience text NOT NULL CHECK (audience IN ('campus', 'promotion', 'campuses', 'all')),
    body varchar(2000) NOT NULL CHECK (btrim(body) <> ''),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    edited_at timestamptz,
    deleted_at timestamptz,
    hidden_at timestamptz,
    hidden_by uuid,
    hidden_reason varchar(500),
    FOREIGN KEY (campus_id, promotion_id) REFERENCES studysen.promotions (campus_id, id),
    CHECK ((author_kind = 'student') = (author_id IS NOT NULL)),
    CHECK (author_kind <> 'student' OR author_id = posted_by),
    CHECK ((author_kind = 'club') = (club_id IS NOT NULL)),
    CHECK (author_kind <> 'promotion' OR (promotion_id IS NOT NULL AND audience = 'promotion')),
    CHECK ((audience = 'promotion') = (promotion_id IS NOT NULL)),
    CHECK (author_kind = 'club' OR audience IN ('campus', 'promotion')),
    CHECK ((hidden_at IS NULL) = (hidden_by IS NULL) AND (hidden_at IS NULL) = (hidden_reason IS NULL))
);
CREATE INDEX posts_feed ON studysen.posts (created_at DESC, id DESC) WHERE deleted_at IS NULL;
CREATE INDEX posts_publisher ON studysen.posts (posted_by, created_at);

-- Audience intercampus explicite : la liste des campus visés.
CREATE TABLE studysen.post_campuses (
    post_id uuid NOT NULL REFERENCES studysen.posts ON DELETE CASCADE,
    campus_id uuid NOT NULL REFERENCES studysen.campuses,
    PRIMARY KEY (post_id, campus_id)
);
CREATE INDEX post_campuses_campus ON studysen.post_campuses (campus_id);

CREATE TABLE studysen.comments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    post_id uuid NOT NULL REFERENCES studysen.posts ON DELETE CASCADE,
    author_id uuid NOT NULL REFERENCES studysen.users ON DELETE CASCADE,
    body varchar(1000) NOT NULL CHECK (btrim(body) <> ''),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    deleted_at timestamptz,
    hidden_at timestamptz,
    hidden_by uuid,
    hidden_reason varchar(500),
    CHECK ((hidden_at IS NULL) = (hidden_by IS NULL) AND (hidden_at IS NULL) = (hidden_reason IS NULL))
);
CREATE INDEX comments_post ON studysen.comments (post_id, created_at);
CREATE INDEX comments_author ON studysen.comments (author_id, created_at);

CREATE TABLE studysen.reactions (
    post_id uuid NOT NULL REFERENCES studysen.posts ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES studysen.users ON DELETE CASCADE,
    emoji text NOT NULL CHECK (emoji IN ('👍', '❤️', '🎉', '😂', '😮')),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (post_id, user_id)
);

-- Un signalement vise une publication ou un commentaire, jamais les deux.
CREATE TABLE studysen.reports (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    reporter_id uuid NOT NULL REFERENCES studysen.users ON DELETE CASCADE,
    post_id uuid REFERENCES studysen.posts ON DELETE CASCADE,
    comment_id uuid REFERENCES studysen.comments ON DELETE CASCADE,
    reason varchar(500) NOT NULL CHECK (btrim(reason) <> ''),
    status text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'dismissed', 'actioned')),
    note varchar(500) NOT NULL DEFAULT '',
    decided_by uuid,
    decided_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK ((post_id IS NULL) <> (comment_id IS NULL)),
    CHECK ((status = 'open') = (decided_at IS NULL)),
    CHECK ((decided_at IS NULL) = (decided_by IS NULL)),
    CHECK (decided_by <> reporter_id)
);
CREATE UNIQUE INDEX report_open_once ON studysen.reports
    (reporter_id, COALESCE(post_id, comment_id)) WHERE status = 'open';
CREATE INDEX reports_queue ON studysen.reports (status, created_at);
CREATE INDEX reports_reporter ON studysen.reports (reporter_id, created_at);

-- Journal en ajout seul de la modération et des rôles de campus.
CREATE TABLE studysen.social_events (
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    actor_id uuid NOT NULL,
    action text NOT NULL CHECK (action IN ('post.deleted', 'post.hidden', 'comment.hidden', 'report.dismissed',
        'role.granted', 'role.revoked')),
    resource_id uuid NOT NULL,
    subject_id uuid,
    note varchar(500) NOT NULL DEFAULT '',
    request_id text NOT NULL CHECK (length(request_id) BETWEEN 26 AND 64)
);
CREATE INDEX social_events_resource ON studysen.social_events (resource_id, occurred_at);

GRANT SELECT, INSERT (user_id, role, campus_id, promotion_id, granted_by, ends_at),
    UPDATE (revoked_by, revoked_at) ON studysen.scoped_roles TO studysen_api;
GRANT SELECT, INSERT (author_kind, author_id, club_id, campus_id, promotion_id, posted_by, audience, body),
    UPDATE (body, edited_at, deleted_at, hidden_at, hidden_by, hidden_reason) ON studysen.posts TO studysen_api;
GRANT SELECT, INSERT ON studysen.post_campuses TO studysen_api;
GRANT SELECT, INSERT (post_id, author_id, body), UPDATE (deleted_at, hidden_at, hidden_by, hidden_reason)
    ON studysen.comments TO studysen_api;
GRANT SELECT, INSERT, UPDATE (emoji, created_at), DELETE ON studysen.reactions TO studysen_api;
GRANT SELECT, INSERT (reporter_id, post_id, comment_id, reason),
    UPDATE (status, note, decided_by, decided_at) ON studysen.reports TO studysen_api;
GRANT SELECT, INSERT ON studysen.social_events TO studysen_api;

-- +goose Down
LOCK TABLE studysen.social_events, studysen.reports, studysen.reactions, studysen.comments,
    studysen.post_campuses, studysen.posts, studysen.scoped_roles IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM studysen.posts) OR EXISTS (SELECT FROM studysen.scoped_roles)
       OR EXISTS (SELECT FROM studysen.social_events) THEN
        RAISE EXCEPTION 'Retour destructif interdit sur des données existantes';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP TABLE studysen.social_events, studysen.reports, studysen.reactions, studysen.comments,
    studysen.post_campuses, studysen.posts, studysen.scoped_roles;
