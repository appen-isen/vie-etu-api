//go:build integration

package integration_test

import (
	"fmt"
	"testing"
	"time"
)

func TestRoles(t *testing.T) {
	s := setup(t)
	campus := s.id("INSERT INTO studysen.campuses (name) VALUES ('Campus rôles') RETURNING id::text")
	promotion := s.id("INSERT INTO studysen.promotions (campus_id,name) VALUES ($1,'Groupe rôles') RETURNING id::text", campus)
	p := pair{campus, promotion}
	club := s.id(`INSERT INTO studysen.clubs (name,campus_id) VALUES ('Club rôles',$1) RETURNING id::text`, campus)
	var created []string
	defer func() {
		s.exec(`DELETE FROM studysen.club_integration_requests WHERE campus_id=$1`, campus)
		for _, table := range []string{"club_events", "missions", "membership_requests", "club_members"} {
			s.exec(`DELETE FROM studysen.`+table+` WHERE club_id IN (SELECT id FROM studysen.clubs WHERE campus_id=$1)`, campus)
		}
		s.exec(`DELETE FROM studysen.clubs WHERE campus_id=$1`, campus)
		s.exec(`DELETE FROM studysen.platform_events`)
		s.exec(`DELETE FROM studysen.platform_admins`)
		for _, id := range created {
			s.exec(`DELETE FROM studysen.promotions WHERE campus_id=$1`, id)
			s.exec(`DELETE FROM studysen.campuses WHERE id=$1`, id)
		}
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
	president, secretary, treasurer, activity, comms := ready("PresR"), ready("SecR"), ready("TresR"), ready("ActR"), ready("ComR")
	candidate, admin := ready("CandR"), ready("AdminR")
	s.exec(`INSERT INTO studysen.club_members (club_id,user_id,role) VALUES ($1,$2,'president'),($1,$3,'member'),
		($1,$4,'member'),($1,$5,'member'),($1,$6,'member')`, club, president.id, secretary.id, treasurer.id, activity.id, comms.id)
	base := "/clubs/" + club
	assign := func(a account, role string, until *time.Time) {
		t.Helper()
		body := fmt.Sprintf(`{"role":%q}`, role)
		if until != nil {
			body = fmt.Sprintf(`{"role":%q,"mandate_ends_at":%q}`, role, until.UTC().Format(time.RFC3339))
		}
		s.call(president.token, "PUT", base+"/members/"+a.id, body, 200, "")
	}
	end := time.Now().Add(90 * 24 * time.Hour)
	assign(secretary, "secretary", &end)
	assign(treasurer, "treasurer", nil)
	assign(activity, "activity_manager", nil)
	assign(comms, "communication_manager", nil)

	// Matrice : chaque rôle n'obtient que ses permissions, dans son club.
	req := s.call(candidate.token, "POST", base+"/requests", `{"message":""}`, 201, "")
	mission := fmt.Sprintf(`{"assignee_id":%q,"title":"Stand","reference_minutes":60}`, comms.id)
	for _, tc := range []struct {
		a                                 account
		requests, missions, members, edit int
	}{
		{secretary, 200, 403, 200, 403},
		{treasurer, 403, 403, 200, 403},
		{activity, 403, 201, 200, 403},
		{comms, 403, 403, 200, 403},
	} {
		s.call(tc.a.token, "GET", base+"/requests", "", tc.requests, map[int]string{403: "club_role_required"}[tc.requests])
		s.call(tc.a.token, "POST", base+"/missions", mission, tc.missions, map[int]string{403: "club_role_required"}[tc.missions])
		s.call(tc.a.token, "GET", base+"/members", "", tc.members, "")
		s.call(tc.a.token, "PATCH", base, `{"activity":"Débats"}`, tc.edit, "president_required")
	}
	s.call(secretary.token, "POST", "/club-requests/"+req["id"].(string)+"/decision", `{"decision":"accept"}`, 200, "")
	s.call(secretary.token, "PUT", base+"/members/"+treasurer.id, `{"role":"member"}`, 403, "president_required")
	s.call(candidate.token, "GET", base+"/members", "", 403, "club_role_required")
	if r := clubRoles(s, secretary, club); r["role"] != "secretary" || r["mandate_ends_at"] == nil ||
		!hasPerm(r, "club.memberships.review") || hasPerm(r, "club.missions.assign") {
		t.Fatalf("rôles du secrétaire %v", r)
	}
	team := s.get(candidate.token, base)["team"].([]any)
	if len(team) != 5 || team[0].(object)["role"] != "president" || team[1].(object)["role"] != "secretary" {
		t.Fatalf("équipe officielle %v", team)
	}

	// Mandat échu : la personne reste membre sans aucun droit de bureau.
	s.exec(`UPDATE studysen.club_members SET mandate_ends_at=now()-interval '1 minute' WHERE club_id=$1 AND user_id=$2`, club, secretary.id)
	s.call(secretary.token, "GET", base+"/requests", "", 403, "club_role_required")
	if r := clubRoles(s, secretary, club); r["role"] != "member" || r["mandate_ends_at"] != nil || len(r["permissions"].([]any)) != 0 {
		t.Fatalf("mandat échu encore actif %v", r)
	}
	if len(s.get(candidate.token, base)["team"].([]any)) != 4 {
		t.Fatal("mandat échu encore dans l'équipe officielle")
	}
	for _, body := range []string{`{"role":"member","mandate_ends_at":"` + end.UTC().Format(time.RFC3339) + `"}`,
		`{"role":"secretary","mandate_ends_at":"2020-01-01T00:00:00Z"}`} {
		s.call(president.token, "PUT", base+"/members/"+secretary.id, body, 400, "invalid_request")
	}
	if _, err := s.db.Exec(s.ctx, `UPDATE studysen.club_members SET mandate_ends_at=now()+interval '1 day'
		WHERE club_id=$1 AND role='president'`, club); err == nil {
		t.Fatal("présidence à échéance acceptée")
	}

	// BDE : un seul par campus, sans rôle activity_manager.
	s.exec(`INSERT INTO studysen.platform_admins (user_id) VALUES ($1)`, admin.id)
	bdeReq := s.call(candidate.token, "POST", "/club-integrations", `{"name":"BDE rôles","kind":"bde"}`, 201, "")
	if bdeReq["kind"] != "bde" {
		t.Fatalf("demande de BDE %v", bdeReq)
	}
	s.call(treasurer.token, "POST", "/club-integrations", `{"name":"Autre BDE","kind":"bde"}`, 409, "bde_exists")
	bde := s.call(admin.token, "POST", "/admin/club-integrations/"+bdeReq["id"].(string)+"/decision", `{"decision":"accept"}`, 200, "")["club_id"].(string)
	if d := s.get(treasurer.token, "/clubs/"+bde); d["kind"] != "bde" {
		t.Fatalf("BDE créé %v", d)
	}
	s.call(treasurer.token, "POST", "/club-integrations", `{"name":"BDE bis","kind":"bde"}`, 409, "bde_exists")
	s.call(treasurer.token, "POST", "/clubs/"+bde+"/requests", `{"message":""}`, 201, "")
	s.exec(`INSERT INTO studysen.club_members (club_id,user_id,role) VALUES ($1,$2,'member')`, bde, activity.id)
	s.call(candidate.token, "PUT", "/clubs/"+bde+"/members/"+activity.id, `{"role":"activity_manager"}`, 400, "invalid_request")
	s.call(candidate.token, "PUT", "/clubs/"+bde+"/members/"+activity.id, `{"role":"event_manager"}`, 200, "")
	if _, err := s.db.Exec(s.ctx, `UPDATE studysen.club_members SET role='activity_manager' WHERE club_id=$1 AND user_id=$2`, bde, activity.id); err == nil {
		t.Fatal("rôle activity_manager accepté au BDE")
	}
	if r := s.get(activity.token, "/me/roles")["clubs"].([]any); len(r) != 2 || r[0].(object)["kind"] != "bde" ||
		r[0].(object)["role"] != "event_manager" || r[1].(object)["role"] != "activity_manager" {
		t.Fatalf("rôles cumulés %v", r)
	}

	// Référentiel des campus : administrateur global uniquement.
	s.call(president.token, "POST", "/admin/campuses", `{"name":"Campus créé"}`, 403, "global_admin_required")
	newCampus := s.call(admin.token, "POST", "/admin/campuses", `{"name":"Campus créé"}`, 201, "")
	created = append(created, newCampus["id"].(string))
	s.call(admin.token, "POST", "/admin/campuses", `{"name":"Campus créé"}`, 409, "already_exists")
	promo := "/admin/campuses/" + newCampus["id"].(string) + "/promotions"
	s.call(admin.token, "POST", promo, `{"name":"CIR 2029"}`, 201, "")
	s.call(admin.token, "POST", promo, `{"name":"CIR 2029"}`, 409, "already_exists")
	s.call(admin.token, "POST", "/admin/campuses/b63ef490-157d-4c0d-b97b-0f83283a44c9/promotions", `{"name":"X"}`, 404, "not_found")
	found := false
	for _, c := range s.get(candidate.token, "/campuses")["items"].([]any) {
		if c.(object)["id"] == newCampus["id"] && len(c.(object)["promotions"].([]any)) == 1 {
			found = true
		}
	}
	if !found {
		t.Fatal("campus créé absent du référentiel")
	}
	s.verify(`SELECT count(*)=2 FROM studysen.platform_events WHERE action IN ('campus.created','promotion.created') AND actor_id=$1`, admin.id)
}
