-- Réservé au propriétaire du schéma, hors chemins HTTP. La marge conserve
-- toutes les fenêtres de renvoi même si les durées des preuves sont réduites.
BEGIN;
DELETE FROM studysen.auth_rate_limits WHERE expires_at <= now();
DELETE FROM studysen.auth_challenges WHERE expires_at < now() - interval '1 day';
COMMIT;
