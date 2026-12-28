//go:build integration

package integration_test

import (
	"fmt"
	"testing"
)

const (
	createSession = "/auth/sessions"
	refreshPath   = "/auth/sessions/refresh"
)

// connect parcourt la vraie connexion : preuve e-mail, continuation, puis
// session. Aucune session n'est fabriquée en SQL.
func (s *suite) connect(local string, p pair, fresh bool) (string, object) {
	s.t.Helper()
	l := s.issue(local)
	continuation := s.call("", "POST", verifyEmail, l.proof(false), 200, "")["continuation_token"].(string)
	if fresh {
		s.continueProfile(l, continuation, "POST", createSession, "", 403, "onboarding_required")
		s.continueProfile(l, continuation, "PATCH", "/me", p.profile(local), 200, "")
	}
	// Sans le secret de l'appareil initiateur, la requête sort du contrat.
	if x := s.send(continuation, "POST", createSession, ""); x.err != nil || x.status != 401 {
		s.t.Fatalf("finalisation sans contexte: %d %v", x.status, x.err)
	}
	s.continueProfile(newLogin(), continuation, "POST", createSession, "", 401, "invalid_proof")
	tokens := s.continueProfile(l, continuation, "POST", createSession, "", 201, "")
	// Une preuve ne finalise qu'une seule session.
	s.continueProfile(l, continuation, "POST", createSession, "", 401, "invalid_proof")
	s.continueProfile(l, continuation, "GET", "/me", "", 401, "invalid_proof")
	me := s.get(tokens["access_token"].(string), "/me")
	// La même boîte peut se reconnecter aussitôt depuis un autre téléphone.
	s.allowResend(l)
	return me["id"].(string), tokens
}

func refreshBody(tokens object) string {
	return fmt.Sprintf(`{"refresh_token":%q}`, tokens["refresh_token"])
}

func TestSessions(t *testing.T) {
	s := setup(t)
	s.verify(`SELECT NOT has_table_privilege('studysen_api','studysen.sessions','DELETE')
		AND NOT has_column_privilege('studysen_api','studysen.sessions','user_id','UPDATE')
		AND NOT has_column_privilege('studysen_api','studysen.sessions','absolute_expires_at','UPDATE')
		AND NOT has_column_privilege('studysen_api','studysen.sessions','authenticated_at','UPDATE')
		AND NOT has_table_privilege('studysen_api','studysen.session_refresh_tokens','DELETE')
		AND NOT has_column_privilege('studysen_api','studysen.session_refresh_tokens','token_hash','UPDATE')`)
	campus := s.id("INSERT INTO studysen.campuses (name) VALUES ('Campus sessions') RETURNING id::text")
	promotion := s.id("INSERT INTO studysen.promotions (campus_id,name) VALUES ($1,'Groupe sessions') RETURNING id::text", campus)
	p := pair{campus, promotion}
	var users []string
	defer func() {
		s.exec("DELETE FROM studysen.affiliation_requests WHERE campus_id=$1", campus)
		for _, id := range users {
			s.exec("DELETE FROM studysen.users WHERE id=$1", id)
		}
		s.exec("DELETE FROM studysen.promotions WHERE id=$1", promotion)
		s.exec("DELETE FROM studysen.campuses WHERE id=$1", campus)
	}()

	id, first := s.connect("Mobile", p, true)
	users = append(users, id)
	s.verify(`SELECT method='otp' AND absolute_expires_at - authenticated_at = interval '90 days'
		AND access_expires_at <= clock_timestamp() + interval '10 minutes'
		AND idle_expires_at > clock_timestamp() + interval '29 days'
		FROM studysen.sessions WHERE id=$1`, first["session_id"])
	s.verify(`SELECT count(*)=1 AND bool_and(octet_length(token_hash)=32 AND consumed_at IS NULL)
		FROM studysen.session_refresh_tokens WHERE session_id=$1`, first["session_id"])
	roles := s.get(first["access_token"].(string), "/me/roles")
	if len(roles["clubs"].([]any)) != 0 || len(roles["school_agent_campuses"].([]any)) != 0 {
		t.Fatalf("rôles d'un nouveau compte %v", roles)
	}

	// Rotation : la nouvelle paire remplace l'ancienne, l'échéance maximale ne bouge pas.
	s.call(first["access_token"].(string), "POST", refreshPath, refreshBody(first), 400, "invalid_request")
	s.call("", "POST", refreshPath, `{"refresh_token":"`+first["access_token"].(string)+`"}`, 401, "invalid_proof")
	second := s.call("", "POST", refreshPath, refreshBody(first), 200, "")
	if second["session_id"] != first["session_id"] || second["absolute_expires_at"] != first["absolute_expires_at"] ||
		second["refresh_token"] == first["refresh_token"] || second["access_token"] == first["access_token"] {
		t.Fatalf("rotation incorrecte %v", second)
	}
	s.call(first["access_token"].(string), "GET", "/me", "", 401, "invalid_proof")
	s.get(second["access_token"].(string), "/me")

	// Rejeu d'un jeton consommé : toute la famille est révoquée et tracée.
	s.call("", "POST", refreshPath, refreshBody(first), 401, "invalid_proof")
	s.call(second["access_token"].(string), "GET", "/me", "", 401, "invalid_proof")
	s.call("", "POST", refreshPath, refreshBody(second), 401, "invalid_proof")
	s.verify(`SELECT revocation_reason='refresh_reuse' FROM studysen.sessions WHERE id=$1`, first["session_id"])
	s.verify(`SELECT count(*)=1 FROM studysen.security_audit_events WHERE action='session.reuse_detected' AND user_id=$1`, id)

	// Deux appareils : liste, déconnexion ciblée idempotente, session d'un tiers introuvable.
	_, phone := s.connect("Mobile", p, false)
	_, tablet := s.connect("Mobile", p, false)
	list := s.get(phone["access_token"].(string), "/me/sessions")["items"].([]any)
	if len(list) != 2 {
		t.Fatalf("sessions actives %v", list)
	}
	for _, item := range list {
		o := item.(object)
		if (o["id"] == phone["session_id"]) != (o["current"] == true) {
			t.Fatalf("session courante mal identifiée %v", list)
		}
	}
	otherID, stranger := s.connect("Autre", p, true)
	users = append(users, otherID)
	tabletPath := "/me/sessions/" + tablet["session_id"].(string)
	s.call(stranger["access_token"].(string), "DELETE", tabletPath, "", 404, "not_found")
	s.call(phone["access_token"].(string), "DELETE", tabletPath, "", 204, "")
	s.call(phone["access_token"].(string), "DELETE", tabletPath, "", 204, "")
	s.call(tablet["access_token"].(string), "GET", "/me", "", 401, "invalid_proof")
	s.call("", "POST", refreshPath, refreshBody(tablet), 401, "invalid_proof")
	s.get(stranger["access_token"].(string), "/me")

	// Échéance maximale dépassée : plus de renouvellement possible.
	s.exec(`UPDATE studysen.sessions SET authenticated_at=now()-interval '91 days',
		access_expires_at=now()-interval '1 day', idle_expires_at=now()-interval '1 day',
		absolute_expires_at=now()-interval '1 day' WHERE id=$1`, stranger["session_id"])
	s.call("", "POST", refreshPath, refreshBody(stranger), 401, "invalid_proof")

	// Deux renouvellements simultanés du même jeton : un seul gagnant, puis
	// le perdant est traité comme un rejeu (le client doit sérialiser).
	start := make(chan struct{})
	results := make(chan exchange, 2)
	for range 2 {
		go func() {
			<-start
			results <- s.send("", "POST", refreshPath, refreshBody(phone))
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a.status == 401 {
		a, b = b, a
	}
	won := s.check(a, "POST", refreshPath, refreshBody(phone), 200, "")
	s.check(b, "POST", refreshPath, refreshBody(phone), 401, "invalid_proof")
	s.call(won["access_token"].(string), "GET", "/me", "", 401, "invalid_proof")

	// Déconnexion globale : preuve récente exigée, continuations invalidées.
	_, laptop := s.connect("Mobile", p, false)
	s.exec(`UPDATE studysen.sessions SET authenticated_at=now()-interval '6 minutes' WHERE id=$1`, laptop["session_id"])
	s.call(laptop["access_token"].(string), "DELETE", "/me/sessions", "", 403, "reauthentication_required")
	_, recent := s.connect("Mobile", p, false)
	s.call(recent["access_token"].(string), "DELETE", "/me/sessions", "", 204, "")
	for _, tokens := range []object{laptop, recent} {
		s.call(tokens["access_token"].(string), "GET", "/me", "", 401, "invalid_proof")
		s.call("", "POST", refreshPath, refreshBody(tokens), 401, "invalid_proof")
	}
	s.verify(`SELECT NOT EXISTS (SELECT FROM studysen.sessions WHERE user_id=$1 AND revoked_at IS NULL)`, id)
	s.verify(`SELECT count(*)=1 FROM studysen.security_audit_events WHERE action='session.revoked_all' AND user_id=$1`, id)
}
