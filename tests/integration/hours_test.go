//go:build integration

package integration_test

import (
	"fmt"
	"testing"
)

func TestHours(t *testing.T) {
	s := setup(t)
	s.verify(`SELECT NOT has_table_privilege('studysen_api','studysen.hour_ledger','UPDATE,DELETE,TRUNCATE')
		AND NOT has_table_privilege('studysen_api','studysen.hour_events','UPDATE,DELETE,TRUNCATE')
		AND NOT has_table_privilege('studysen_api','studysen.school_agents','INSERT,UPDATE,DELETE')
		AND NOT has_table_privilege('studysen_api','studysen.missions','UPDATE,DELETE')
		AND NOT has_table_privilege('studysen_api','studysen.hour_declarations','DELETE')
		AND NOT has_column_privilege('studysen_api','studysen.hour_declarations','user_id','UPDATE')
		AND NOT has_column_privilege('studysen_api','studysen.hour_declarations','mission_id','UPDATE')
		AND NOT has_column_privilege('studysen_api','studysen.hour_declarations','club_id','UPDATE')
		AND NOT has_column_privilege('studysen_api','studysen.hour_validators','user_id','UPDATE')`)

	campus := s.id("INSERT INTO studysen.campuses (name) VALUES ('Campus heures') RETURNING id::text")
	other := s.id("INSERT INTO studysen.campuses (name) VALUES ('Campus distant') RETURNING id::text")
	promotion := s.id("INSERT INTO studysen.promotions (campus_id,name) VALUES ($1,'Groupe heures') RETURNING id::text", campus)
	p := pair{campus, promotion}
	club := func(name, campus string) string {
		return s.id(`INSERT INTO studysen.clubs (name,campus_id) VALUES ($1,$2) RETURNING id::text`, name, campus)
	}
	clubA, clubB, clubC := club("Heures A", campus), club("Heures B", campus), club("Heures C", other)
	defer func() {
		clubs := []any{clubA, clubB, clubC}
		// Le registre suit ses déclarations par suppression en cascade.
		for _, table := range []string{"hour_events", "hour_declarations", "missions",
			"hour_validators", "membership_requests", "club_members"} {
			s.exec(`DELETE FROM studysen.`+table+` WHERE club_id IN ($1,$2,$3)`, clubs...)
		}
		s.exec(`DELETE FROM studysen.school_agents WHERE campus_id IN ($1,$2)`, campus, other)
		s.exec(`DELETE FROM studysen.clubs WHERE id IN ($1,$2,$3)`, clubs...)
		s.exec(`DELETE FROM studysen.student_identities WHERE campus_id=$1`, campus)
		s.exec(`DELETE FROM studysen.affiliation_requests WHERE campus_id=$1`, campus)
		s.exec(`DELETE FROM studysen.promotions WHERE campus_id=$1`, campus)
		s.exec(`DELETE FROM studysen.campuses WHERE id IN ($1,$2)`, campus, other)
	}()

	ready := func(name string) account {
		a := s.account()
		s.review(a, s.patch(a, p.profile(name)), p, true, true)
		return a
	}
	president, manager, student, outsider := ready("PresH"), ready("RespH"), ready("EtuH"), ready("ExtH")
	agent, distant, plain := ready("AgentH"), ready("AgentLoin"), ready("SansRole")
	s.exec(`INSERT INTO studysen.club_members (club_id,user_id,role) VALUES
		($1,$2,'president'),($1,$3,'activity_manager'),($4,$5,'president'),($6,$5,'president')`,
		clubA, president.id, manager.id, clubB, outsider.id, clubC)
	s.exec(`INSERT INTO studysen.school_agents (user_id,campus_id) VALUES ($1,$2),($3,$4)`,
		agent.id, campus, distant.id, other)

	// Parcours complet : candidature puis acceptation par le club.
	req := s.call(student.token, "POST", "/clubs/"+clubA+"/requests", `{"message":"Motivé"}`, 201, "")
	s.call(president.token, "POST", "/club-requests/"+req["id"].(string)+"/decision", `{"decision":"accept"}`, 200, "")
	// L'étudiant rejoint aussi le club B, sans y recevoir de droit.
	reqB := s.call(student.token, "POST", "/clubs/"+clubB+"/requests", `{"message":""}`, 201, "")
	s.call(outsider.token, "POST", "/club-requests/"+reqB["id"].(string)+"/decision", `{"decision":"accept"}`, 200, "")

	// Attribution : équipe du club seulement, attributaire membre du club.
	missionBody := func(assignee account, minutes int) string {
		return fmt.Sprintf(`{"assignee_id":%q,"title":"Stand forum","description":"Tenir le stand","reference_minutes":%d}`, assignee.id, minutes)
	}
	s.call("", "POST", "/clubs/"+clubA+"/missions", missionBody(student, 120), 401, "invalid_proof")
	s.call(student.token, "POST", "/clubs/"+clubA+"/missions", missionBody(student, 120), 403, "club_role_required")
	s.call(manager.token, "POST", "/clubs/"+clubC+"/missions", missionBody(student, 120), 403, "club_role_required")
	s.call(manager.token, "POST", "/clubs/"+clubA+"/missions", missionBody(outsider, 120), 409, "not_member")
	mission := s.call(manager.token, "POST", "/clubs/"+clubA+"/missions", missionBody(student, 120), 201, "")
	missionID := mission["id"].(string)
	if mission["assignee_pseudonym"] != "EtuH" || mission["reference_minutes"] != float64(120) || mission["declaration_status"] != nil {
		t.Fatalf("mission incorrecte %v", mission)
	}
	if list := s.get(student.token, "/me/missions")["items"].([]any); len(list) != 1 || list[0].(object)["id"] != missionID {
		t.Fatalf("missions du titulaire %v", list)
	}
	s.call(student.token, "GET", "/clubs/"+clubA+"/missions", "", 403, "club_role_required")
	if len(s.get(president.token, "/clubs/"+clubA+"/missions")["items"].([]any)) != 1 {
		t.Fatal("missions du club incorrectes")
	}

	// Déclaration : attributaire uniquement, une seule déclaration vivante.
	s.call(outsider.token, "POST", "/missions/"+missionID+"/declarations", `{"minutes":90}`, 404, "not_found")
	decl := s.call(student.token, "POST", "/missions/"+missionID+"/declarations", `{"minutes":90,"comment":"Forum"}`, 201, "")
	declID := decl["id"].(string)
	if decl["status"] != "submitted" || decl["credited_minutes"] != float64(0) || decl["club_reviewed_at"] != nil {
		t.Fatalf("déclaration incorrecte %v", decl)
	}
	s.call(student.token, "POST", "/missions/"+missionID+"/declarations", `{"minutes":30}`, 409, "declaration_exists")
	dashboard := s.get(student.token, "/me/hours")
	if dashboard["pending_minutes"] != float64(90) || dashboard["acquired_minutes"] != float64(0) {
		t.Fatalf("tableau de bord initial %v", dashboard)
	}

	// Prévalidation : président ou délégué explicite, motif pour un retour.
	s.call(manager.token, "GET", "/clubs/"+clubA+"/hour-declarations", "", 403, "validator_required")
	s.call(manager.token, "POST", "/hour-declarations/"+declID+"/prevalidation", `{"decision":"prevalidate"}`, 403, "validator_required")
	s.call(outsider.token, "POST", "/hour-declarations/"+declID+"/prevalidation", `{"decision":"prevalidate"}`, 403, "validator_required")
	s.call(outsider.token, "GET", "/clubs/"+clubA+"/hour-declarations", "", 403, "validator_required")
	s.call(president.token, "GET", "/clubs/"+clubB+"/hour-declarations", "", 403, "validator_required")
	if q := s.get(president.token, "/clubs/"+clubA+"/hour-declarations")["items"].([]any); len(q) != 1 ||
		q[0].(object)["student"].(object)["pseudonym"] != "EtuH" {
		t.Fatalf("file du club %v", q)
	}
	s.call(president.token, "POST", "/hour-declarations/"+declID+"/prevalidation", `{"decision":"return"}`, 400, "invalid_request")
	returned := s.call(president.token, "POST", "/hour-declarations/"+declID+"/prevalidation",
		`{"decision":"return","note":"Durée à justifier"}`, 200, "")
	if returned["status"] != "returned" || returned["note"] != "Durée à justifier" {
		t.Fatalf("retour incorrect %v", returned)
	}
	s.call(president.token, "POST", "/hour-declarations/"+declID+"/prevalidation", `{"decision":"prevalidate"}`, 409, "declaration_closed")
	s.call(outsider.token, "PATCH", "/me/hour-declarations/"+declID, `{"minutes":60}`, 404, "not_found")
	resubmitted := s.call(student.token, "PATCH", "/me/hour-declarations/"+declID, `{"minutes":60,"comment":"Corrigé"}`, 200, "")
	if resubmitted["status"] != "submitted" || resubmitted["minutes"] != float64(60) || resubmitted["club_reviewed_at"] != nil {
		t.Fatalf("correction incorrecte %v", resubmitted)
	}
	s.call(student.token, "PATCH", "/me/hour-declarations/"+declID, `{"minutes":60}`, 409, "declaration_closed")

	// Délégation : président seul, membre du club, idempotente, avec trace dans le journal.
	s.call(manager.token, "PUT", "/clubs/"+clubA+"/hour-validators/"+manager.id, "", 403, "president_required")
	s.call(president.token, "PUT", "/clubs/"+clubA+"/hour-validators/"+outsider.id, "", 409, "not_member")
	s.call(president.token, "PUT", "/clubs/"+clubA+"/hour-validators/"+president.id, "", 400, "invalid_request")
	for range 2 {
		if v := s.call(president.token, "PUT", "/clubs/"+clubA+"/hour-validators/"+manager.id, "", 200, ""); v["user_id"] != manager.id {
			t.Fatalf("délégation incorrecte %v", v)
		}
	}
	s.verify(`SELECT count(*)=1 FROM studysen.hour_events WHERE action='validator.granted' AND subject_id=$1`, manager.id)
	if v := s.get(manager.token, "/clubs/"+clubA+"/hour-validators")["items"].([]any); len(v) != 1 || v[0].(object)["pseudonym"] != "RespH" {
		t.Fatalf("liste des délégués %v", v)
	}
	s.call(student.token, "GET", "/clubs/"+clubA+"/hour-validators", "", 403, "validator_required")

	// La carte des rôles reflète les relations persistées, club par club.
	clubRole := func(a account, club string) object {
		t.Helper()
		for _, c := range s.get(a.token, "/me/roles")["clubs"].([]any) {
			if o := c.(object); o["club_id"] == club {
				return o
			}
		}
		return nil
	}
	if r := clubRole(president, clubA); r["role"] != "president" || !hasPerm(r, "club.hours.delegate") || !hasPerm(r, "club.hours.prevalidate") {
		t.Fatalf("rôles du président %v", r)
	}
	if r := clubRole(manager, clubA); r["role"] != "activity_manager" || !hasPerm(r, "club.hours.prevalidate") ||
		hasPerm(r, "club.hours.delegate") || !hasPerm(r, "club.missions.assign") || hasPerm(r, "club.memberships.review") {
		t.Fatalf("rôles du délégué %v", r)
	}
	if r := clubRole(student, clubB); r["role"] != "member" || len(r["permissions"].([]any)) != 0 {
		t.Fatalf("rôles du membre %v", r)
	}
	if campuses := s.get(agent.token, "/me/roles")["school_agent_campuses"].([]any); len(campuses) != 1 || campuses[0] != campus {
		t.Fatalf("habilitation scolaire %v", campuses)
	}
	if campuses := s.get(president.token, "/me/roles")["school_agent_campuses"].([]any); len(campuses) != 0 {
		t.Fatal("droit scolaire implicite pour un président")
	}

	// Personne ne prévalide sa propre déclaration, même président.
	own := s.call(manager.token, "POST", "/clubs/"+clubA+"/missions", missionBody(president, 60), 201, "")
	ownDecl := s.call(president.token, "POST", "/missions/"+own["id"].(string)+"/declarations", `{"minutes":45}`, 201, "")
	ownID := ownDecl["id"].(string)
	s.call(president.token, "POST", "/hour-declarations/"+ownID+"/prevalidation", `{"decision":"prevalidate"}`, 403, "self_review_forbidden")
	s.call(manager.token, "POST", "/hour-declarations/"+ownID+"/prevalidation", `{"decision":"prevalidate"}`, 200, "")

	prevalidated := s.call(manager.token, "POST", "/hour-declarations/"+declID+"/prevalidation", `{"decision":"prevalidate","note":"ignorée"}`, 200, "")
	if prevalidated["status"] != "prevalidated" || prevalidated["note"] != "" || prevalidated["credited_minutes"] != float64(0) {
		t.Fatalf("prévalidation incorrecte %v", prevalidated)
	}
	// Une prévalidation ne crédite rien.
	dashboard = s.get(student.token, "/me/hours")
	if dashboard["pending_minutes"] != float64(60) || dashboard["acquired_minutes"] != float64(0) || len(dashboard["ledger"].([]any)) != 0 {
		t.Fatalf("prévalidation créditée %v", dashboard)
	}
	s.verify(`SELECT NOT EXISTS (SELECT FROM studysen.hour_ledger WHERE user_id=$1)`, student.id)

	// Approbation : agent du campus du club uniquement.
	s.call(plain.token, "GET", "/school/hour-declarations", "", 403, "school_agent_required")
	s.call(president.token, "POST", "/hour-declarations/"+declID+"/approval", `{"decision":"approve"}`, 403, "school_agent_required")
	s.call(distant.token, "POST", "/hour-declarations/"+declID+"/approval", `{"decision":"approve"}`, 403, "school_agent_required")
	if q := s.get(distant.token, "/school/hour-declarations")["items"].([]any); len(q) != 0 {
		t.Fatalf("file d'un autre campus divulguée %v", q)
	}
	if q := s.get(agent.token, "/school/hour-declarations")["items"].([]any); len(q) != 2 {
		t.Fatalf("file administrative %v", q)
	}
	// Requête hors contrat : seul le statut de refus est vérifié.
	for _, query := range []string{"/school/hour-declarations?status=submitted", "/clubs/" + clubA + "/hour-declarations?status=draft"} {
		if x := s.send(agent.token, "GET", query, ""); x.err != nil || x.status != 400 {
			t.Fatalf("filtre invalide accepté %s: %d %v", query, x.status, x.err)
		}
	}

	// Deux approbations simultanées : un seul crédit.
	start := make(chan struct{})
	results := make(chan exchange, 2)
	for range 2 {
		go func() {
			<-start
			results <- s.send(agent.token, "POST", "/hour-declarations/"+declID+"/approval", `{"decision":"approve"}`)
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.status == 409 {
		first, second = second, first
	}
	approved := s.check(first, "POST", "/hour-declarations/"+declID+"/approval", `{"decision":"approve"}`, 200, "")
	s.check(second, "POST", "/hour-declarations/"+declID+"/approval", `{"decision":"approve"}`, 409, "declaration_closed")
	if approved["status"] != "approved" || approved["credited_minutes"] != float64(60) || approved["school_reviewed_at"] == nil {
		t.Fatalf("approbation incorrecte %v", approved)
	}
	s.verify(`SELECT count(*)=1 AND sum(minutes)=60 FROM studysen.hour_ledger WHERE declaration_id=$1 AND kind='credit'`, declID)
	if _, err := s.db.Exec(s.ctx, `UPDATE studysen.hour_declarations SET minutes=600 WHERE id=$1`, declID); err == nil {
		t.Fatal("déclaration approuvée modifiable")
	}
	dashboard = s.get(student.token, "/me/hours")
	if dashboard["acquired_minutes"] != float64(60) || dashboard["pending_minutes"] != float64(0) {
		t.Fatalf("crédit absent du tableau de bord %v", dashboard)
	}

	// Séparation des revues : le valideur du club ne peut pas aussi approuver.
	s.exec(`INSERT INTO studysen.school_agents (user_id,campus_id) VALUES ($1,$2)`, manager.id, campus)
	s.call(manager.token, "POST", "/hour-declarations/"+ownID+"/approval", `{"decision":"approve"}`, 403, "self_review_forbidden")
	s.call(agent.token, "POST", "/hour-declarations/"+ownID+"/approval", `{"decision":"refuse"}`, 400, "invalid_request")
	refused := s.call(agent.token, "POST", "/hour-declarations/"+ownID+"/approval", `{"decision":"refuse","note":"Hors périmètre"}`, 200, "")
	if refused["status"] != "refused" || refused["note"] != "Hors périmètre" || refused["credited_minutes"] != float64(0) {
		t.Fatalf("refus incorrect %v", refused)
	}
	// Un refus libère la mission ; l'annulation aussi, avant approbation.
	again := s.call(president.token, "POST", "/missions/"+own["id"].(string)+"/declarations", `{"minutes":30}`, 201, "")
	s.call(manager.token, "POST", "/me/hour-declarations/"+again["id"].(string)+"/cancellation", "", 404, "not_found")
	s.call(president.token, "POST", "/me/hour-declarations/"+again["id"].(string)+"/cancellation", "", 204, "")
	s.call(president.token, "POST", "/me/hour-declarations/"+again["id"].(string)+"/cancellation", "", 409, "declaration_closed")
	s.call(student.token, "POST", "/me/hour-declarations/"+declID+"/cancellation", "", 409, "declaration_closed")

	// Correction après approbation : écriture motivée, solde jamais négatif.
	s.call(student.token, "POST", "/hour-declarations/"+declID+"/adjustments", `{"minutes":30,"reason":"Moi-même"}`, 403, "school_agent_required")
	s.call(distant.token, "POST", "/hour-declarations/"+declID+"/adjustments", `{"minutes":-15,"reason":"Erreur"}`, 403, "school_agent_required")
	s.call(manager.token, "POST", "/hour-declarations/"+declID+"/adjustments", `{"minutes":-15,"reason":"Erreur"}`, 403, "self_review_forbidden")
	s.call(agent.token, "POST", "/hour-declarations/"+declID+"/adjustments", `{"minutes":-61,"reason":"Erreur"}`, 409, "negative_balance")
	s.call(agent.token, "POST", "/hour-declarations/"+ownID+"/adjustments", `{"minutes":10,"reason":"Erreur"}`, 409, "declaration_closed")
	adjusted := s.call(agent.token, "POST", "/hour-declarations/"+declID+"/adjustments", `{"minutes":-15,"reason":"Pause déduite"}`, 200, "")
	if adjusted["credited_minutes"] != float64(45) || adjusted["minutes"] != float64(60) || adjusted["status"] != "approved" {
		t.Fatalf("ajustement incorrect %v", adjusted)
	}
	dashboard = s.get(student.token, "/me/hours")
	ledger := dashboard["ledger"].([]any)
	if dashboard["acquired_minutes"] != float64(45) || len(ledger) != 2 ||
		ledger[0].(object)["kind"] != "credit" || ledger[1].(object)["reason"] != "Pause déduite" {
		t.Fatalf("registre incohérent %v", dashboard)
	}
	history := dashboard["history"].([]any)
	actions := make([]string, len(history))
	for i, e := range history {
		actions[i] = e.(object)["action"].(string)
		if _, leaked := e.(object)["actor_id"]; leaked {
			t.Fatal("acteur divulgué dans l'historique")
		}
	}
	want := []string{"mission.assigned", "declaration.submitted", "declaration.returned", "declaration.resubmitted",
		"declaration.prevalidated", "declaration.approved", "declaration.adjusted"}
	if fmt.Sprint(actions) != fmt.Sprint(want) {
		t.Fatalf("historique %v, attendu %v", actions, want)
	}
	// Le total acquis se réconcilie avec le registre ; un solde négatif est
	// refusé par la base même hors API.
	s.verify(`SELECT sum(minutes)=45 FROM studysen.hour_ledger WHERE user_id=$1`, student.id)
	if _, err := s.db.Exec(s.ctx, `INSERT INTO studysen.hour_ledger (declaration_id,user_id,kind,minutes,reason,actor_id)
		VALUES ($1,$2,'adjustment',-100,'forcé',$3)`, declID, student.id, agent.id); err == nil {
		t.Fatal("solde négatif accepté par la base")
	}
	if _, err := s.db.Exec(s.ctx, `INSERT INTO studysen.hour_ledger (declaration_id,user_id,kind,minutes,actor_id)
		VALUES ($1,$2,'credit',10,$3)`, ownID, president.id, agent.id); err == nil {
		t.Fatal("crédit d'une déclaration refusée accepté par la base")
	}
	s.verify(`SELECT count(*)=1 FROM studysen.hour_events WHERE resource_id=$1 AND action='declaration.approved'
		AND actor_id=$2 AND length(request_id) >= 26`, declID, agent.id)

	// Révocation : le délégué perd immédiatement le droit de prévalider.
	s.call(president.token, "DELETE", "/clubs/"+clubA+"/hour-validators/"+manager.id, "", 204, "")
	s.call(president.token, "DELETE", "/clubs/"+clubA+"/hour-validators/"+manager.id, "", 404, "not_found")
	s.call(manager.token, "GET", "/clubs/"+clubA+"/hour-declarations", "", 403, "validator_required")
	s.verify(`SELECT count(*)=1 FROM studysen.hour_events WHERE action='validator.revoked' AND subject_id=$1`, manager.id)

	// Le manager du club A n'agit pas sur le club B où l'étudiant est aussi membre.
	missionB := s.call(outsider.token, "POST", "/clubs/"+clubB+"/missions", missionBody(student, 30), 201, "")
	declB := s.call(student.token, "POST", "/missions/"+missionB["id"].(string)+"/declarations", `{"minutes":30}`, 201, "")
	s.call(president.token, "POST", "/hour-declarations/"+declB["id"].(string)+"/prevalidation", `{"decision":"prevalidate"}`, 403, "validator_required")
	s.call(student.token, "POST", "/clubs/"+clubB+"/missions", missionBody(student, 30), 403, "club_role_required")
	if len(s.get(student.token, "/me/missions")["items"].([]any)) != 2 {
		t.Fatal("missions multi-clubs incorrectes")
	}
}
