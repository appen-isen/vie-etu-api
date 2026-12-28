//go:build integration

package integration_test

import (
	"fmt"
	"testing"
)

func TestClubManagement(t *testing.T) {
	s := setup(t)
	s.verify(`SELECT NOT has_column_privilege('studysen_api','studysen.clubs','name','UPDATE')
		AND NOT has_column_privilege('studysen_api','studysen.clubs','campus_id','UPDATE')
		AND NOT has_column_privilege('studysen_api','studysen.club_members','user_id','UPDATE')
		AND NOT has_column_privilege('studysen_api','studysen.club_members','club_id','UPDATE')
		AND NOT has_table_privilege('studysen_api','studysen.club_events','UPDATE,DELETE,TRUNCATE')`)
	campus := s.id("INSERT INTO studysen.campuses (name) VALUES ('Campus équipe') RETURNING id::text")
	promotion := s.id("INSERT INTO studysen.promotions (campus_id,name) VALUES ($1,'Groupe équipe') RETURNING id::text", campus)
	p := pair{campus, promotion}
	club := s.id(`INSERT INTO studysen.clubs (name,campus_id) VALUES ('Club équipe',$1) RETURNING id::text`, campus)
	defer func() {
		for _, table := range []string{"club_events", "hour_validators", "membership_requests", "club_members"} {
			s.exec(`DELETE FROM studysen.`+table+` WHERE club_id=$1`, club)
		}
		s.exec(`DELETE FROM studysen.platform_events WHERE resource_id=$1`, club)
		s.exec(`DELETE FROM studysen.platform_admins`)
		s.exec(`DELETE FROM studysen.clubs WHERE id=$1`, club)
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
	president, future, member, outsider, admin := ready("PresEq"), ready("FuturEq"), ready("MembreEq"), ready("ExtEq"), ready("AdminEq")
	s.exec(`INSERT INTO studysen.club_members (club_id,user_id,role) VALUES ($1,$2,'president'),($1,$3,'member'),($1,$4,'member')`,
		club, president.id, future.id, member.id)
	s.exec(`INSERT INTO studysen.platform_admins (user_id) VALUES ($1)`, admin.id)
	if _, err := s.db.Exec(s.ctx, `UPDATE studysen.club_members SET role='president' WHERE club_id=$1 AND user_id=$2`, club, member.id); err == nil {
		t.Fatal("deux présidents acceptés par la base")
	}
	base := "/clubs/" + club

	// Fiche : président seulement, nom immuable par l'API.
	s.call(member.token, "PATCH", base, `{"description":"Piratée"}`, 403, "president_required")
	s.call(admin.token, "PATCH", base, `{"description":"Piratée"}`, 403, "president_required")
	edited := s.call(president.token, "PATCH", base, `{"description":"Nouvelle présentation","logo":"🦉"}`, 200, "")
	if edited["description"] != "Nouvelle présentation" || edited["logo"] != "🦉" || edited["name"] != "Club équipe" || edited["activity"] != "" {
		t.Fatalf("fiche incorrecte %v", edited)
	}

	// Équipe : liste réservée au staff, rôles attribués par le président.
	s.call(member.token, "GET", base+"/members", "", 403, "club_role_required")
	if list := s.get(president.token, base+"/members")["items"].([]any); len(list) != 3 || list[0].(object)["role"] != "president" {
		t.Fatalf("membres %v", list)
	}
	role := func(name string) string { return fmt.Sprintf(`{"role":%q}`, name) }
	s.call(member.token, "PUT", base+"/members/"+future.id, role("activity_manager"), 403, "president_required")
	s.call(president.token, "PUT", base+"/members/"+president.id, role("member"), 409, "presidency_transfer_required")
	s.call(president.token, "PUT", base+"/members/"+outsider.id, role("activity_manager"), 404, "not_found")
	if x := s.send(president.token, "PUT", base+"/members/"+future.id, role("president")); x.err != nil || x.status != 400 {
		t.Fatalf("présidence attribuée par changement de rôle: %d", x.status)
	}
	promoted := s.call(president.token, "PUT", base+"/members/"+future.id, role("vice_president"), 200, "")
	if promoted["role"] != "vice_president" || promoted["pseudonym"] != "FuturEq" {
		t.Fatalf("promotion incorrecte %v", promoted)
	}
	s.get(future.token, base+"/requests")
	if r := clubRoles(s, future, club); !hasPerm(r, "club.memberships.review") || hasPerm(r, "club.team.manage") {
		t.Fatalf("rôles du vice-président %v", r)
	}
	s.verify(`SELECT count(*)=1 FROM studysen.club_events WHERE club_id=$1 AND action='member.role_changed'
		AND subject_id=$2 AND note='member → vice_president'`, club, future.id)

	// Retrait : fin de l'adhésion et de la délégation, qui ne renaît pas au retour.
	s.call(president.token, "PUT", base+"/hour-validators/"+member.id, "", 200, "")
	s.call(member.token, "DELETE", base+"/members/"+future.id, "", 403, "president_required")
	s.call(president.token, "DELETE", base+"/members/"+member.id, "", 204, "")
	s.call(president.token, "DELETE", base+"/members/"+member.id, "", 404, "not_found")
	s.verify(`SELECT NOT EXISTS (SELECT FROM studysen.hour_validators WHERE club_id=$1 AND user_id=$2 AND revoked_at IS NULL)`, club, member.id)
	s.call(member.token, "GET", base+"/hour-declarations", "", 403, "validator_required")
	back := s.call(member.token, "POST", base+"/requests", `{"message":"Je reviens"}`, 201, "")
	s.call(president.token, "POST", "/club-requests/"+back["id"].(string)+"/decision", `{"decision":"accept"}`, 200, "")
	if r := clubRoles(s, member, club); r["role"] != "member" || hasPerm(r, "club.hours.prevalidate") {
		t.Fatalf("délégation ressuscitée %v", r)
	}

	// Départ volontaire ; le président doit d'abord transmettre.
	s.call(member.token, "DELETE", "/me/clubs/"+club, "", 204, "")
	s.call(member.token, "DELETE", "/me/clubs/"+club, "", 404, "not_found")
	s.call(president.token, "DELETE", "/me/clubs/"+club, "", 409, "presidency_transfer_required")

	// Transmission de la présidence : preuve récente, successeur membre.
	transfer := fmt.Sprintf(`{"successor_id":%q}`, future.id)
	stale := s.session(president.id, 10)
	s.call(stale, "POST", base+"/presidency", transfer, 403, "reauthentication_required")
	s.call(future.token, "POST", base+"/presidency", transfer, 403, "president_required")
	s.call(president.token, "POST", base+"/presidency", fmt.Sprintf(`{"successor_id":%q}`, outsider.id), 404, "not_found")
	s.call(president.token, "POST", base+"/presidency", transfer, 204, "")
	if r := clubRoles(s, future, club); r["role"] != "president" || !hasPerm(r, "club.hours.delegate") {
		t.Fatalf("présidence non transmise %v", r)
	}
	if r := clubRoles(s, president, club); r["role"] != "member" {
		t.Fatalf("ancien président %v", r)
	}
	s.call(president.token, "PATCH", base, `{"activity":"Débats"}`, 403, "president_required")
	s.verify(`SELECT count(*)=1 FROM studysen.club_members WHERE club_id=$1 AND role='president' AND user_id=$2`, club, future.id)

	// Désactivation puis réactivation par l'administrateur global, équipe intacte.
	s.call(admin.token, "POST", "/admin/clubs/"+club+"/deactivation", `{"reason":"Bureau absent"}`, 204, "")
	s.call(future.token, "PATCH", base, `{"activity":"Débats"}`, 404, "not_found")
	s.call(future.token, "POST", base+"/presidency", fmt.Sprintf(`{"successor_id":%q}`, president.id), 404, "not_found")
	s.call(future.token, "POST", "/admin/clubs/"+club+"/reactivation", `{"reason":"Bureau élu"}`, 403, "global_admin_required")
	s.call(admin.token, "POST", "/admin/clubs/"+club+"/reactivation", `{"reason":"Bureau élu"}`, 204, "")
	s.call(admin.token, "POST", "/admin/clubs/"+club+"/reactivation", `{"reason":"Encore"}`, 409, "club_active")
	if detail := s.get(outsider.token, base); detail["team"].([]any)[0].(object)["pseudonym"] != "FuturEq" {
		t.Fatalf("équipe perdue à la réactivation %v", detail)
	}
	s.call(future.token, "PATCH", base, `{"activity":"Débats"}`, 200, "")
	s.verify(`SELECT count(*)=1 FROM studysen.platform_events WHERE action='club.reactivated' AND resource_id=$1 AND note='Bureau élu'`, club)
	s.verify(`SELECT count(*)=6 FROM studysen.club_events WHERE club_id=$1`, club)
}

// clubRoles extrait la carte des rôles du titulaire pour un club.
func clubRoles(s *suite, a account, club string) object {
	s.t.Helper()
	for _, c := range s.get(a.token, "/me/roles")["clubs"].([]any) {
		if o := c.(object); o["club_id"] == club {
			return o
		}
	}
	return object{}
}

// hasPerm indique si la carte des rôles d'un club contient une permission.
func hasPerm(o object, p string) bool {
	list, _ := o["permissions"].([]any)
	for _, v := range list {
		if v == p {
			return true
		}
	}
	return false
}
