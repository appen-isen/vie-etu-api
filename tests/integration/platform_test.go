//go:build integration

package integration_test

import (
	"fmt"
	"testing"
)

func TestPlatform(t *testing.T) {
	s := setup(t)
	s.verify(`SELECT NOT has_table_privilege('studysen_api','studysen.platform_admins','DELETE,TRUNCATE')
		AND NOT has_column_privilege('studysen_api','studysen.platform_admins','user_id','UPDATE')
		AND NOT has_table_privilege('studysen_api','studysen.platform_events','UPDATE,DELETE,TRUNCATE')
		AND NOT has_table_privilege('studysen_api','studysen.clubs','DELETE')
		AND NOT has_column_privilege('studysen_api','studysen.clubs','name','UPDATE')
		AND NOT has_column_privilege('studysen_api','studysen.club_integration_requests','requester_id','UPDATE')
		AND NOT has_column_privilege('studysen_api','studysen.club_integration_requests','campus_id','UPDATE')`)
	campus := s.id("INSERT INTO studysen.campuses (name) VALUES ('Campus APPEN') RETURNING id::text")
	promotion := s.id("INSERT INTO studysen.promotions (campus_id,name) VALUES ($1,'Groupe APPEN') RETURNING id::text", campus)
	p := pair{campus, promotion}
	defer func() {
		s.exec(`DELETE FROM studysen.platform_admins`)
		s.exec(`DELETE FROM studysen.platform_events`)
		s.exec(`DELETE FROM studysen.club_integration_requests WHERE campus_id=$1`, campus)
		s.exec(`DELETE FROM studysen.membership_requests WHERE club_id IN (SELECT id FROM studysen.clubs WHERE campus_id=$1)`, campus)
		s.exec(`DELETE FROM studysen.club_members WHERE club_id IN (SELECT id FROM studysen.clubs WHERE campus_id=$1)`, campus)
		s.exec(`DELETE FROM studysen.clubs WHERE campus_id=$1`, campus)
		s.exec(`DELETE FROM studysen.student_identities WHERE campus_id=$1`, campus)
		s.exec(`DELETE FROM studysen.affiliation_requests WHERE campus_id=$1`, campus)
		s.exec(`DELETE FROM studysen.promotions WHERE campus_id=$1`, campus)
		s.exec(`DELETE FROM studysen.campuses WHERE id=$1`, campus)
	}()
	ready := func(name string) account {
		a := s.account()
		s.review(a, s.patch(a, p.profile(name)), p, true, true)
		return a
	}
	admin, founder, student, successor := ready("PresAPPEN"), ready("Fondateur"), ready("EtuAPPEN"), ready("Successeur")

	// Premier mandat attribué par l'opérateur ; un second mandat actif est refusé par la base.
	s.exec(`INSERT INTO studysen.platform_admins (user_id) VALUES ($1)`, admin.id)
	if _, err := s.db.Exec(s.ctx, `INSERT INTO studysen.platform_admins (user_id) VALUES ($1)`, student.id); err == nil {
		t.Fatal("second mandat global actif accepté")
	}
	if r := s.get(admin.token, "/me/roles"); r["global_admin"] != true || len(r["school_agent_campuses"].([]any)) != 0 {
		t.Fatalf("rôles de l'administrateur %v", r)
	}
	if s.get(student.token, "/me/roles")["global_admin"] != false {
		t.Fatal("mandat global attribué à tort")
	}

	// Demande d'intégration : étudiant attesté, campus déduit de l'attestation.
	fresh := s.account()
	s.call(fresh.token, "POST", "/club-integrations", `{"name":"Club robotique"}`, 403, "onboarding_required")
	unverified := s.account()
	s.patch(unverified, p.profile("NonAtteste"))
	s.call(unverified.token, "POST", "/club-integrations", `{"name":"Club robotique"}`, 403, "verification_required")
	body := `{"name":"Club robotique","description":"Construire des robots","activity":"Technologie"}`
	request := s.call(founder.token, "POST", "/club-integrations", body, 201, "")
	requestID := request["id"].(string)
	if request["campus_id"] != campus || request["status"] != "pending" || request["club_id"] != nil {
		t.Fatalf("demande incorrecte %v", request)
	}
	s.call(student.token, "POST", "/club-integrations", `{"name":"CLUB ROBOTIQUE"}`, 409, "club_name_taken")
	existing := s.id(`INSERT INTO studysen.clubs (name,campus_id) VALUES ('Club ancien APPEN',$1) RETURNING id::text`, campus)
	s.call(student.token, "POST", "/club-integrations", `{"name":"club ancien appen"}`, 409, "club_name_taken")

	// Seul l'administrateur global consulte et décide.
	s.call(founder.token, "GET", "/admin/club-integrations", "", 403, "global_admin_required")
	s.call(founder.token, "POST", "/admin/club-integrations/"+requestID+"/decision", `{"decision":"accept"}`, 403, "global_admin_required")
	if q := s.get(admin.token, "/admin/club-integrations")["items"].([]any); len(q) != 1 || q[0].(object)["requester_pseudonym"] != "Fondateur" {
		t.Fatalf("file d'intégration %v", q)
	}
	s.call(admin.token, "POST", "/admin/club-integrations/"+requestID+"/decision", `{"decision":"refuse"}`, 400, "invalid_request")
	own := s.call(admin.token, "POST", "/club-integrations", `{"name":"Club du président"}`, 201, "")
	s.call(admin.token, "POST", "/admin/club-integrations/"+own["id"].(string)+"/decision", `{"decision":"accept"}`, 403, "self_review_forbidden")

	accepted := s.call(admin.token, "POST", "/admin/club-integrations/"+requestID+"/decision", `{"decision":"accept","note":"Bienvenue"}`, 200, "")
	clubID, _ := accepted["club_id"].(string)
	if accepted["status"] != "accepted" || clubID == "" || accepted["decided_at"] == nil {
		t.Fatalf("acceptation incorrecte %v", accepted)
	}
	s.call(admin.token, "POST", "/admin/club-integrations/"+requestID+"/decision", `{"decision":"accept"}`, 409, "integration_closed")
	detail := s.get(student.token, "/clubs/"+clubID)
	if detail["name"] != "Club robotique" || detail["campus_id"] != campus || len(detail["team"].([]any)) != 1 ||
		detail["team"].([]any)[0].(object)["role"] != "president" {
		t.Fatalf("club créé incorrect %v", detail)
	}
	roles := s.get(founder.token, "/me/roles")["clubs"].([]any)
	if len(roles) != 1 || !hasPerm(roles[0].(object), "club.team.manage") {
		t.Fatalf("présidence du fondateur %v", roles)
	}
	// L'administrateur global n'acquiert aucun rôle dans le club créé.
	s.call(admin.token, "GET", "/clubs/"+clubID+"/requests", "", 403, "club_role_required")
	s.call(admin.token, "GET", "/school/hour-declarations", "", 403, "school_agent_required")

	// Retrait et refus motivé.
	other := s.call(student.token, "POST", "/club-integrations", `{"name":"Club échecs"}`, 201, "")
	s.call(founder.token, "POST", "/me/club-integrations/"+other["id"].(string)+"/withdrawal", "", 404, "not_found")
	s.call(student.token, "POST", "/me/club-integrations/"+other["id"].(string)+"/withdrawal", "", 204, "")
	s.call(student.token, "POST", "/me/club-integrations/"+other["id"].(string)+"/withdrawal", "", 409, "integration_closed")
	again := s.call(student.token, "POST", "/club-integrations", `{"name":"Club échecs"}`, 201, "")
	refused := s.call(admin.token, "POST", "/admin/club-integrations/"+again["id"].(string)+"/decision",
		`{"decision":"refuse","note":"Doublon avec le club de jeux"}`, 200, "")
	if refused["status"] != "refused" || refused["note"] != "Doublon avec le club de jeux" || refused["club_id"] != nil {
		t.Fatalf("refus incorrect %v", refused)
	}
	if mine := s.get(student.token, "/me/club-integrations")["items"].([]any); len(mine) != 2 {
		t.Fatalf("historique du demandeur %v", mine)
	}

	// Désactivation motivée : le club sort de l'annuaire et n'accepte plus rien.
	deactivate := "/admin/clubs/" + existing + "/deactivation"
	s.call(founder.token, "POST", deactivate, `{"reason":"Inactif"}`, 403, "global_admin_required")
	s.call(admin.token, "POST", deactivate, `{"reason":"  "}`, 400, "invalid_request")
	s.call(admin.token, "POST", "/admin/clubs/b63ef490-157d-4c0d-b97b-0f83283a44c9/deactivation", `{"reason":"Inactif"}`, 404, "not_found")
	s.call(admin.token, "POST", deactivate, `{"reason":"Inactif depuis deux ans"}`, 204, "")
	s.call(admin.token, "POST", deactivate, `{"reason":"Encore"}`, 409, "club_deactivated")
	s.call(student.token, "GET", "/clubs/"+existing, "", 404, "not_found")
	if findClub(s.get(student.token, "/clubs")["items"].([]any), existing) != nil {
		t.Fatal("club désactivé encore listé")
	}
	s.call(student.token, "POST", "/clubs/"+existing+"/requests", `{"message":""}`, 404, "not_found")
	s.exec(`INSERT INTO studysen.club_members (club_id,user_id,role) VALUES ($1,$2,'president'),($1,$3,'member')`,
		existing, founder.id, student.id)
	s.call(founder.token, "POST", "/clubs/"+existing+"/missions",
		fmt.Sprintf(`{"assignee_id":%q,"title":"Stand","reference_minutes":60}`, student.id), 404, "not_found")

	// Transfert : preuve récente, successeur attesté, un seul mandat actif.
	stale := account{admin.id, admin.subject, s.session(admin.id, 10)}
	transfer := fmt.Sprintf(`{"successor_id":%q}`, successor.id)
	s.call(stale.token, "POST", "/admin/transfer", transfer, 403, "reauthentication_required")
	s.call(founder.token, "POST", "/admin/transfer", transfer, 403, "global_admin_required")
	s.call(admin.token, "POST", "/admin/transfer", fmt.Sprintf(`{"successor_id":%q}`, unverified.id), 400, "invalid_request")
	s.call(admin.token, "POST", "/admin/transfer", fmt.Sprintf(`{"successor_id":%q}`, admin.id), 400, "invalid_request")
	s.call(admin.token, "POST", "/admin/transfer", transfer, 204, "")
	s.call(admin.token, "GET", "/admin/club-integrations", "", 403, "global_admin_required")
	if s.get(successor.token, "/me/roles")["global_admin"] != true {
		t.Fatal("mandat non transmis")
	}
	s.get(successor.token, "/admin/club-integrations?status=accepted")
	s.verify(`SELECT count(*)=1 FROM studysen.platform_admins WHERE ended_at IS NULL AND user_id=$1 AND granted_by=$2`, successor.id, admin.id)
	s.verify(`SELECT count(*)=1 FROM studysen.platform_events WHERE action='admin.transferred' AND actor_id=$1 AND subject_id=$2`, admin.id, successor.id)
	s.verify(`SELECT count(*)=1 FROM studysen.platform_events WHERE action='integration.accepted' AND resource_id=$1`, requestID)
	s.verify(`SELECT count(*)=1 FROM studysen.platform_events WHERE action='club.deactivated' AND note='Inactif depuis deux ans'`)
}
