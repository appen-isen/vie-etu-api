//go:build integration

package integration_test

import (
	"testing"
)

func findClub(items []any, id string) object {
	for _, it := range items {
		if o := it.(object); o["id"] == id {
			return o
		}
	}
	return nil
}

func TestClubs(t *testing.T) {
	s := setup(t)
	s.verify(`SELECT NOT has_table_privilege('studysen_api','studysen.clubs','INSERT,UPDATE,DELETE')
		AND NOT has_column_privilege('studysen_api','studysen.club_members','user_id','UPDATE')
		AND NOT has_table_privilege('studysen_api','studysen.membership_requests','DELETE')
		AND NOT has_column_privilege('studysen_api','studysen.membership_requests','club_id','UPDATE')
		AND NOT has_column_privilege('studysen_api','studysen.membership_requests','user_id','UPDATE')`)

	campus := s.id("INSERT INTO studysen.campuses (name) VALUES ('Campus clubs') RETURNING id::text")
	promotion := s.id("INSERT INTO studysen.promotions (campus_id,name) VALUES ($1,'Groupe clubs') RETURNING id::text", campus)
	p := pair{campus, promotion}
	clubA := s.id(`INSERT INTO studysen.clubs (name,logo,description,activity,campus_id)
		VALUES ('Club A','🌱','Description A','Atelier','` + campus + `') RETURNING id::text`)
	clubB := s.id(`INSERT INTO studysen.clubs (name,logo,description,activity,campus_id)
		VALUES ('Club B','🦊','Description B','Sport','` + campus + `') RETURNING id::text`)
	defer func() {
		s.exec(`DELETE FROM studysen.membership_requests WHERE club_id IN ($1,$2)`, clubA, clubB)
		s.exec(`DELETE FROM studysen.club_members WHERE club_id IN ($1,$2)`, clubA, clubB)
		s.exec(`DELETE FROM studysen.clubs WHERE id IN ($1,$2)`, clubA, clubB)
		s.exec(`DELETE FROM studysen.student_identities WHERE campus_id=$1`, campus)
		s.exec(`DELETE FROM studysen.affiliation_requests WHERE campus_id=$1`, campus)
		s.exec(`DELETE FROM studysen.promotions WHERE campus_id=$1`, campus)
		s.exec(`DELETE FROM studysen.campuses WHERE id=$1`, campus)
	}()

	// Le staff est provisionné par l'opérateur, comme les clubs.
	staff := s.account()
	staffProfile := s.patch(staff, p.profile("StaffA"))
	s.review(staff, staffProfile, p, true, true)
	s.patch(staff, `{"show_name":true}`)
	s.exec("INSERT INTO studysen.club_members (club_id,user_id,role) VALUES ($1,$2,'president'),($3,$2,'vice_president')",
		clubA, staff.id, clubB)

	ready := func(name string) account {
		a := s.account()
		profile := s.patch(a, p.profile(name))
		s.review(a, profile, p, true, true)
		return a
	}
	applicant, second := ready("Candidat"), ready("Candidat2")
	noAffiliation := s.account()
	s.patch(noAffiliation, p.profile("SansAffil"))
	fresh := s.account()

	// L'annuaire est lisible par toute session, même incomplète.
	if club := findClub(s.get(fresh.token, "/clubs")["items"].([]any), clubA); club == nil ||
		club["my_request_status"] != nil || club["my_role"] != nil || club["member_count"] != float64(1) {
		t.Fatalf("annuaire initial incorrect %v", club)
	}
	s.call(fresh.token, "POST", "/clubs/"+clubA+"/requests", `{"message":""}`, 403, "onboarding_required")
	s.call(noAffiliation.token, "POST", "/clubs/"+clubA+"/requests", `{"message":""}`, 403, "verification_required")
	s.call("", "GET", "/clubs", "", 401, "invalid_proof")
	s.call("", "POST", "/clubs/"+clubA+"/requests", `{"message":""}`, 401, "invalid_proof")

	// La fiche expose l'équipe officielle et les noms autorisés.
	detail := s.get(applicant.token, "/clubs/"+clubA)
	team := detail["team"].([]any)
	if len(team) != 1 || team[0].(object)["pseudonym"] != "StaffA" ||
		team[0].(object)["role"] != "president" || team[0].(object)["first_name"] != "Éloïse" ||
		detail["my_request"] != nil || detail["my_role"] != nil {
		t.Fatalf("fiche club incorrecte %v", detail)
	}
	s.call(applicant.token, "GET", "/clubs/b63ef490-157d-4c0d-b97b-0f83283a44c9", "", 404, "not_found")

	// Dépôt, doublon et visibilité côté titulaire.
	created := s.call(applicant.token, "POST", "/clubs/"+clubA+"/requests", `{"message":"Disponible le mardi"}`, 201, "")
	reqID := created["id"].(string)
	if created["status"] != "pending" || created["club_name"] != "Club A" || created["decided_at"] != nil {
		t.Fatalf("demande créée incorrecte %v", created)
	}
	s.call(applicant.token, "POST", "/clubs/"+clubA+"/requests", `{"message":""}`, 409, "request_exists")
	s.call(applicant.token, "POST", "/clubs/b63ef490-157d-4c0d-b97b-0f83283a44c9/requests", `{"message":""}`, 404, "not_found")
	mine := s.get(applicant.token, "/me/club-requests")["items"].([]any)
	if len(mine) != 1 || mine[0].(object)["id"] != reqID {
		t.Fatalf("historique incorrect %v", mine)
	}
	club := findClub(s.get(applicant.token, "/clubs")["items"].([]any), clubA)
	if club["my_request_status"] != "pending" || club["my_role"] != nil {
		t.Fatalf("état lecteur incorrect %v", club)
	}
	if got := s.get(applicant.token, "/clubs/"+clubA)["my_request"].(object); got["id"] != reqID || got["status"] != "pending" {
		t.Fatalf("my_request incorrect %v", got)
	}

	// La file est réservée à l'équipe du club.
	s.call(applicant.token, "GET", "/clubs/"+clubA+"/requests", "", 403, "club_role_required")
	s.call(second.token, "GET", "/clubs/"+clubB+"/requests", "", 403, "club_role_required")
	queue := s.get(staff.token, "/clubs/"+clubA+"/requests")["items"].([]any)
	if len(queue) != 1 {
		t.Fatalf("file incorrecte %v", queue)
	}
	item := queue[0].(object)
	applicantView := item["applicant"].(object)
	if item["id"] != reqID || applicantView["pseudonym"] != "Candidat" ||
		applicantView["first_name"] != nil || applicantView["campus_id"] != campus {
		t.Fatalf("projection candidat incorrecte %v", item)
	}

	// Décisions : motif exigé, rôle vérifié, états terminalaux figés.
	s.call(staff.token, "POST", "/club-requests/"+reqID+"/decision", `{"decision":"refuse"}`, 400, "invalid_request")
	s.call(applicant.token, "POST", "/club-requests/"+reqID+"/decision", `{"decision":"accept"}`, 403, "club_role_required")
	info := s.call(staff.token, "POST", "/club-requests/"+reqID+"/decision", `{"decision":"info","note":"Quelle disponibilité ?"}`, 200, "")
	if info["status"] != "info_requested" || info["note"] != "Quelle disponibilité ?" || info["decided_at"] == nil {
		t.Fatalf("info_requested incorrect %v", info)
	}
	s.call(applicant.token, "PATCH", "/me/club-requests/"+reqID, `{"message":"Disponible le mercredi"}`, 200, "")
	replied := s.get(applicant.token, "/me/club-requests")["items"].([]any)[0].(object)
	if replied["status"] != "pending" || replied["message"] != "Disponible le mercredi" ||
		replied["note"] != "Quelle disponibilité ?" || replied["decided_at"] != nil {
		t.Fatalf("réponse incorrecte %v", replied)
	}
	s.call(applicant.token, "PATCH", "/me/club-requests/"+reqID, `{"message":"Encore"}`, 409, "request_closed")
	accepted := s.call(staff.token, "POST", "/club-requests/"+reqID+"/decision", `{"decision":"accept"}`, 200, "")
	if accepted["status"] != "accepted" || accepted["note"] != "" {
		t.Fatalf("acceptation incorrecte %v", accepted)
	}
	s.verify("SELECT count(*)=1 FROM studysen.club_members WHERE club_id=$1 AND user_id=$2 AND role='member'", clubA, applicant.id)
	s.verify("SELECT status='accepted' AND decided_by=$2::uuid FROM studysen.membership_requests WHERE id=$1", reqID, staff.id)
	club = findClub(s.get(applicant.token, "/clubs")["items"].([]any), clubA)
	if club["my_role"] != "member" || club["member_count"] != float64(2) {
		t.Fatalf("adhésion non reflétée %v", club)
	}
	s.call(applicant.token, "POST", "/clubs/"+clubA+"/requests", `{"message":""}`, 409, "already_member")
	s.call(staff.token, "POST", "/club-requests/"+reqID+"/decision", `{"decision":"accept"}`, 409, "request_closed")
	s.call(applicant.token, "POST", "/me/club-requests/"+reqID+"/withdrawal", "", 409, "request_closed")
	s.call(applicant.token, "GET", "/clubs/"+clubA+"/requests", "", 403, "club_role_required")

	// Refus motivé, nouvelle demande possible, puis retrait.
	reqB := s.call(second.token, "POST", "/clubs/"+clubB+"/requests", `{"message":"Pour le club B"}`, 201, "")
	s.call(staff.token, "POST", "/club-requests/"+reqB["id"].(string)+"/decision", `{"decision":"accept"}`, 200, "")
	reqC := s.call(second.token, "POST", "/clubs/"+clubB+"/requests", `{"message":""}`, 409, "already_member")
	_ = reqC
	other := ready("Candidat3")
	reqD := s.call(other.token, "POST", "/clubs/"+clubB+"/requests", `{"message":""}`, 201, "")
	refused := s.call(staff.token, "POST", "/club-requests/"+reqD["id"].(string)+"/decision", `{"decision":"refuse","note":"Profil incomplet"}`, 200, "")
	if refused["status"] != "refused" || refused["note"] != "Profil incomplet" {
		t.Fatalf("refus incorrect %v", refused)
	}
	reqE := s.call(other.token, "POST", "/clubs/"+clubB+"/requests", `{"message":""}`, 201, "")
	s.call(other.token, "POST", "/me/club-requests/"+reqE["id"].(string)+"/withdrawal", "", 204, "")
	withdrawn := s.get(other.token, "/me/club-requests")["items"].([]any)
	if withdrawn[0].(object)["status"] != "withdrawn" {
		t.Fatalf("retrait incorrect %v", withdrawn)
	}
	s.call(other.token, "POST", "/me/club-requests/"+reqE["id"].(string)+"/withdrawal", "", 409, "request_closed")
	s.call(other.token, "PATCH", "/me/club-requests/"+reqD["id"].(string), `{"message":"x"}`, 409, "request_closed")
	s.call(staff.token, "GET", "/clubs/"+clubB+"/requests", "", 200, "")

	// Deux dépôts simultanés : un seul succès, l'autre est refusé.
	race := ready("Candidat4")
	readyCh := make(chan struct{})
	results := make(chan exchange, 2)
	for range 2 {
		go func() {
			<-readyCh
			results <- s.send(race.token, "POST", "/clubs/"+clubA+"/requests", `{"message":"course"}`)
		}()
	}
	close(readyCh)
	first, secondResult := <-results, <-results
	statuses := map[int]int{first.status: 1, secondResult.status: 1}
	if len(statuses) != 2 || statuses[201] != 1 || statuses[409] != 1 {
		t.Fatalf("course d'adhésion: %d et %d", first.status, secondResult.status)
	}
	s.check(first, "POST", "/clubs/"+clubA+"/requests", `{"message":"course"}`, first.status, map[bool]string{true: "request_exists", false: ""}[first.status == 409])
	s.check(secondResult, "POST", "/clubs/"+clubA+"/requests", `{"message":"course"}`, secondResult.status, map[bool]string{true: "request_exists", false: ""}[secondResult.status == 409])
	s.verify("SELECT count(*)=1 FROM studysen.membership_requests WHERE club_id=$1 AND user_id=$2 AND status='pending'", clubA, race.id)
}
