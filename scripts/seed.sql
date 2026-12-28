-- Référentiel fictif du pilote local : campus, promotion et clubs de démonstration.
-- Aucune attestation ni adhésion n'est attribuée. Idempotent.
BEGIN;
INSERT INTO studysen.campuses (name) VALUES ('Campus fictif') ON CONFLICT (name) DO NOTHING;
INSERT INTO studysen.promotions (campus_id, name)
SELECT id, 'Promotion fictive' FROM studysen.campuses WHERE name = 'Campus fictif'
ON CONFLICT (campus_id, name) DO NOTHING;
INSERT INTO studysen.clubs (name, logo, description, activity, campus_id)
SELECT 'Club lecture', '🌱', 'Club fictif de lecture et de rencontres.', 'Lecture', id
FROM studysen.campuses WHERE name = 'Campus fictif'
ON CONFLICT (name) DO NOTHING;
INSERT INTO studysen.clubs (name, logo, description, activity, campus_id)
SELECT 'Club sport', '🦊', 'Club fictif de sport et de bien-être.', 'Sport', id
FROM studysen.campuses WHERE name = 'Campus fictif'
ON CONFLICT (name) DO NOTHING;
INSERT INTO studysen.clubs (name, logo, description, activity, campus_id)
SELECT 'Club culture', '🌙', 'Club fictif de culture et de sorties.', 'Culture', id
FROM studysen.campuses WHERE name = 'Campus fictif'
ON CONFLICT (name) DO NOTHING;
COMMIT;
