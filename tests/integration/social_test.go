//go:build integration

package integration_test

import (
	"fmt"
	"testing"
)

func TestSocial(t *testing.T) {
	s := setup(t)
	s.verify(`SELECT NOT has_table_privilege('studysen_api','studysen.posts','DELETE,TRUNCATE')
		AND NOT has_column_privilege('studysen_api','studysen.posts','posted_by','UPDATE')
		AND NOT has_column_privilege('studysen_api','studysen.posts','audience','UPDATE')
		AND NOT has_column_privilege('studysen_api','studysen.posts','author_id','UPDATE')
		AND NOT has_table_privilege('studysen_api','studysen.comments','DELETE')
		AND NOT has_table_privilege('studysen_api','studysen.reports','DELETE')
		AND NOT has_table_privilege('studysen_api','studysen.social_events','UPDATE,DELETE,TRUNCATE')
		AND NOT has_column_privilege('studysen_api','studysen.scoped_roles','user_id','UPDATE')`)
	north := s.id("INSERT INTO studysen.campuses (name) VALUES ('Campus Nord social') RETURNING id::text")
	south := s.id("INSERT INTO studysen.campuses (name) VALUES ('Campus Sud social') RETURNING id::text")
	promo := func(campus, name string) string {
		return s.id("INSERT INTO studysen.promotions (campus_id,name) VALUES ($1,$2) RETURNING id::text", campus, name)
	}
	p1, p2, q := promo(north, "Nord 1"), promo(north, "Nord 2"), promo(south, "Sud 1")
	club := s.id(`INSERT INTO studysen.clubs (name,campus_id) VALUES ('Club social',$1) RETURNING id::text`, north)
	defer func() {
		for _, c := range []string{north, south} {
			s.exec(`DELETE FROM studysen.posts WHERE campus_id=$1`, c)
			s.exec(`DELETE FROM studysen.scoped_roles WHERE campus_id=$1`, c)
		}
		s.exec(`DELETE FROM studysen.social_events`)
		s.exec(`DELETE FROM studysen.platform_admins`)
		s.exec(`DELETE FROM studysen.club_members WHERE club_id=$1`, club)
		s.exec(`DELETE FROM studysen.clubs WHERE id=$1`, club)
		for _, c := range []string{north, south} {
			s.exec(`DELETE FROM studysen.student_identities WHERE campus_id=$1`, c)
			s.exec(`DELETE FROM studysen.affiliation_requests WHERE campus_id=$1`, c)
			s.exec(`DELETE FROM studysen.promotions WHERE campus_id=$1`, c)
			s.exec(`DELETE FROM studysen.campuses WHERE id=$1`, c)
		}
	}()
	ready := func(name string, p pair) account {
		a := s.account()
		s.review(a, s.patch(a, p.profile(name)), p, true, true)
		return a
	}
	alice, bob, carol := ready("AliceS", pair{north, p1}), ready("BobS", pair{north, p1}), ready("CarolS", pair{north, p2})
	dave, pres, comms := ready("DaveS", pair{south, q}), ready("PresS", pair{north, p1}), ready("ComS", pair{north, p2})
	admin := ready("AdminS", pair{north, p1})
	s.exec(`INSERT INTO studysen.club_members (club_id,user_id,role) VALUES ($1,$2,'president'),($1,$3,'communication_manager'),($1,$4,'member')`,
		club, pres.id, comms.id, bob.id)
	s.exec(`INSERT INTO studysen.platform_admins (user_id) VALUES ($1)`, admin.id)
	unverified := s.account()
	s.patch(unverified, pair{north, p1}.profile("SansAttS"))
	s.call(unverified.token, "GET", "/feed", "", 403, "verification_required")

	post := func(a account, body string, status int, code string) object {
		t.Helper()
		return s.call(a.token, "POST", "/posts", body, status, code)
	}
	sees := func(a account, id string) bool {
		t.Helper()
		// 404 hors audience ; 403 pour un compte sans attestation.
		x := s.send(a.token, "GET", "/posts/"+id, "")
		if x.err != nil || (x.status != 200 && x.status != 404 && x.status != 403) {
			t.Fatalf("lecture inattendue %d %v", x.status, x.err)
		}
		return x.status == 200
	}
	audience := func(id string, want map[*account]bool) {
		t.Helper()
		for a, ok := range want {
			if sees(*a, id) != ok {
				t.Fatalf("audience de %s pour %s : %t attendu", id, a.id, ok)
			}
		}
	}

	// Publications individuelles : campus ou promotion de l'auteur seulement.
	campusPost := post(alice, `{"body":"Bonjour le campus Nord"}`, 201, "")["id"].(string)
	promoPost := post(alice, `{"body":"Révisions ce soir","audience":"promotion"}`, 201, "")
	if promoPost["author"].(object)["name"] != "AliceS" || promoPost["promotion_id"] != p1 {
		t.Fatalf("publication de promotion %v", promoPost)
	}
	audience(campusPost, map[*account]bool{&bob: true, &carol: true, &dave: false})
	audience(promoPost["id"].(string), map[*account]bool{&bob: true, &carol: false, &dave: false})
	post(alice, `{"body":"Tout le monde","audience":"all"}`, 400, "invalid_request")

	// Publications de club : publieurs habilités, audience intercampus explicite.
	clubBody := func(audience, extra string) string {
		return fmt.Sprintf(`{"body":"Soirée du club","author":"club","club_id":%q,"audience":%q%s}`, club, audience, extra)
	}
	post(bob, clubBody("all", ""), 403, "publisher_required")
	southOnly := post(comms, clubBody("campuses", fmt.Sprintf(`,"campus_ids":[%q]`, south)), 201, "")
	if southOnly["author"].(object)["kind"] != "club" || southOnly["author"].(object)["name"] != "Club social" {
		t.Fatalf("auteur club %v", southOnly)
	}
	if _, leaked := southOnly["posted_by"]; leaked {
		t.Fatal("publieur interne exposé au lecteur")
	}
	audience(southOnly["id"].(string), map[*account]bool{&dave: true, &alice: false, &comms: true})
	everyone := post(pres, clubBody("all", ""), 201, "")["id"].(string)
	audience(everyone, map[*account]bool{&dave: true, &alice: true, &unverified: false})
	post(comms, clubBody("campuses", `,"campus_ids":["b63ef490-157d-4c0d-b97b-0f83283a44c9"]`), 400, "invalid_request")
	s.verify(`SELECT posted_by=$2 FROM studysen.posts WHERE id=$1`, everyone, pres.id)

	// Annonces de promotion : délégué ou suppléant attribué par l'administrateur.
	announce := fmt.Sprintf(`{"body":"Annonce officielle","author":"promotion","promotion_id":%q,"audience":"promotion"}`, p1)
	post(bob, announce, 403, "publisher_required")
	grant := func(a account, role, scope, id string) string {
		return fmt.Sprintf(`{"user_id":%q,"role":%q,%q:%q}`, a.id, role, scope, id)
	}
	s.call(bob.token, "POST", "/admin/roles", grant(alice, "class_delegate", "promotion_id", p1), 403, "global_admin_required")
	s.call(admin.token, "POST", "/admin/roles", grant(admin, "class_delegate", "promotion_id", p1), 403, "self_review_forbidden")
	s.call(admin.token, "POST", "/admin/roles", grant(bob, "class_delegate", "promotion_id", p2), 400, "invalid_request")
	delegate := s.call(admin.token, "POST", "/admin/roles", grant(bob, "class_delegate", "promotion_id", p1), 201, "")
	s.call(admin.token, "POST", "/admin/roles", grant(bob, "class_delegate", "promotion_id", p1), 409, "already_exists")
	official := post(bob, announce, 201, "")
	if official["author"].(object)["kind"] != "promotion" || official["author"].(object)["name"] != "Nord 1" {
		t.Fatalf("annonce officielle %v", official)
	}
	audience(official["id"].(string), map[*account]bool{&alice: true, &carol: false})
	if r := s.get(bob.token, "/me/roles")["scoped_roles"].([]any); len(r) != 1 || r[0].(object)["role"] != "class_delegate" {
		t.Fatalf("rôles de promotion %v", r)
	}
	if !hasPerm(clubRoles(s, comms, club), "club.posts.publish") || hasPerm(clubRoles(s, bob, club), "club.posts.publish") {
		t.Fatal("permission de publication du club incorrecte")
	}
	s.call(admin.token, "DELETE", "/admin/roles/"+delegate["id"].(string), "", 204, "")
	s.call(admin.token, "DELETE", "/admin/roles/"+delegate["id"].(string), "", 204, "")
	post(bob, announce, 403, "publisher_required")

	// Fil : uniquement l'accessible, paginé par curseur.
	page := s.get(alice.token, "/feed?limit=2")
	items := page["items"].([]any)
	if len(items) != 2 || items[0].(object)["id"] != official["id"] || page["next_before"] != items[1].(object)["id"] {
		t.Fatalf("première page %v", page)
	}
	rest := s.get(alice.token, "/feed?limit=50&before="+page["next_before"].(string))["items"].([]any)
	if len(rest) != 2 {
		t.Fatalf("page suivante %v", rest)
	}
	if len(s.get(dave.token, "/feed")["items"].([]any)) != 2 {
		t.Fatal("fil du campus Sud incorrect")
	}
	if c := s.get(alice.token, "/feed?club_id="+club)["items"].([]any); len(c) != 1 {
		t.Fatalf("filtre club %v", c)
	}

	// Modification : auteur, publieurs du club ; audience immuable.
	s.call(bob.token, "PATCH", "/posts/"+campusPost, `{"body":"Piraté"}`, 403, "publisher_required")
	s.call(dave.token, "PATCH", "/posts/"+campusPost, `{"body":"Piraté"}`, 404, "not_found")
	if e := s.call(alice.token, "PATCH", "/posts/"+campusPost, `{"body":"Bonjour à tous"}`, 200, ""); e["edited_at"] == nil || e["body"] != "Bonjour à tous" {
		t.Fatalf("modification %v", e)
	}
	s.call(comms.token, "PATCH", "/posts/"+everyone, `{"body":"Soirée reportée"}`, 200, "")
	s.call(bob.token, "PATCH", "/posts/"+everyone, `{"body":"Piraté"}`, 403, "publisher_required")

	// Commentaires et réactions, soumis à la même audience.
	s.call(dave.token, "POST", "/posts/"+campusPost+"/comments", `{"body":"Salut"}`, 404, "not_found")
	comment := s.call(bob.token, "POST", "/posts/"+campusPost+"/comments", `{"body":"Salut Alice"}`, 201, "")
	s.call(alice.token, "DELETE", "/comments/"+comment["id"].(string), "", 404, "not_found")
	if c := s.get(carol.token, "/posts/"+campusPost+"/comments")["items"].([]any); len(c) != 1 {
		t.Fatalf("commentaires %v", c)
	}
	s.call(bob.token, "PUT", "/posts/"+campusPost+"/reaction", `{"emoji":"🎉"}`, 200, "")
	reacted := s.call(bob.token, "PUT", "/posts/"+campusPost+"/reaction", `{"emoji":"❤️"}`, 200, "")
	if reacted["my_reaction"] != "❤️" || reacted["reactions"].(object)["❤️"] != float64(1) || reacted["reactions"].(object)["🎉"] != nil {
		t.Fatalf("réaction remplacée %v", reacted)
	}
	s.call(carol.token, "PUT", "/posts/"+promoPost["id"].(string)+"/reaction", `{"emoji":"🎉"}`, 404, "not_found")
	s.call(bob.token, "DELETE", "/posts/"+campusPost+"/reaction", "", 204, "")
	s.call(bob.token, "DELETE", "/posts/"+campusPost+"/reaction", "", 204, "")
	if c := s.get(alice.token, "/posts/"+campusPost); c["comment_count"] != float64(1) || len(c["reactions"].(object)) != 0 {
		t.Fatalf("totaux %v", c)
	}

	// Signalements et modération dans le périmètre du modérateur.
	report := func(a account, target string, status int, code string) object {
		t.Helper()
		return s.call(a.token, "POST", "/reports", fmt.Sprintf(`{"post_id":%q,"reason":"Contenu déplacé"}`, target), status, code)
	}
	first := report(bob, campusPost, 201, "")["id"].(string)
	report(bob, campusPost, 409, "report_exists")
	report(alice, campusPost, 400, "invalid_request")
	report(dave, campusPost, 404, "not_found")
	report(carol, campusPost, 201, "")
	s.call(alice.token, "GET", "/moderation/reports", "", 403, "moderator_required")
	s.call(admin.token, "POST", "/admin/roles", grant(carol, "campus_moderator", "campus_id", north), 201, "")
	s.call(admin.token, "POST", "/admin/roles", grant(dave, "campus_moderator", "campus_id", south), 201, "")
	queue := s.get(carol.token, "/moderation/reports")["items"].([]any)
	if len(queue) != 2 || queue[0].(object)["publisher_pseudonym"] != "AliceS" || queue[0].(object)["excerpt"] != "Bonjour à tous" {
		t.Fatalf("file de modération %v", queue)
	}
	if len(s.get(dave.token, "/moderation/reports")["items"].([]any)) != 0 {
		t.Fatal("signalement d'un autre campus visible")
	}
	s.call(dave.token, "POST", "/moderation/reports/"+first+"/decision", `{"decision":"hide","note":"x"}`, 404, "not_found")
	s.call(carol.token, "POST", "/moderation/reports/"+first+"/decision", `{"decision":"hide"}`, 400, "invalid_request")
	ownReport := queue[1].(object)["id"].(string)
	s.call(carol.token, "POST", "/moderation/reports/"+ownReport+"/decision", `{"decision":"dismiss"}`, 403, "self_review_forbidden")
	hidden := s.call(carol.token, "POST", "/moderation/reports/"+first+"/decision", `{"decision":"hide","note":"Propos déplacés"}`, 200, "")
	if hidden["status"] != "actioned" {
		t.Fatalf("décision %v", hidden)
	}
	s.call(carol.token, "POST", "/moderation/reports/"+first+"/decision", `{"decision":"dismiss"}`, 409, "report_closed")
	audience(campusPost, map[*account]bool{&bob: false, &alice: true})
	if s.get(alice.token, "/posts/"+campusPost)["hidden"] != true {
		t.Fatal("masquage non signalé à l'auteur")
	}
	s.call(alice.token, "PATCH", "/posts/"+campusPost, `{"body":"Contournement"}`, 409, "content_hidden")
	s.call(alice.token, "POST", "/posts/"+campusPost+"/comments", `{"body":"x"}`, 409, "content_hidden")
	s.verify(`SELECT count(*)=1 FROM studysen.social_events WHERE action='post.hidden' AND resource_id=$1 AND actor_id=$2`, campusPost, carol.id)

	// Modérateur de promotion : seulement les publications de sa promotion ;
	// jamais sur son propre contenu.
	s.call(admin.token, "POST", "/admin/roles", grant(pres, "class_moderator", "promotion_id", p1), 201, "")
	report(carol, everyone, 201, "")
	promoReport := report(bob, promoPost["id"].(string), 201, "")["id"].(string)
	if q := s.get(pres.token, "/moderation/reports")["items"].([]any); len(q) != 1 || q[0].(object)["id"] != promoReport {
		t.Fatalf("périmètre du modérateur de promotion %v", q)
	}
	clubReport := s.get(carol.token, "/moderation/reports")["items"].([]any)
	var everyoneReport string
	for _, f := range clubReport {
		if f.(object)["post_id"] == everyone {
			everyoneReport = f.(object)["id"].(string)
		}
	}
	s.call(admin.token, "POST", "/admin/roles", grant(pres, "campus_moderator", "campus_id", north), 201, "")
	s.call(pres.token, "POST", "/moderation/reports/"+everyoneReport+"/decision", `{"decision":"dismiss"}`, 403, "self_review_forbidden")
	if d := s.call(pres.token, "POST", "/moderation/reports/"+promoReport+"/decision", `{"decision":"dismiss","note":"Rien d'anormal"}`, 200, ""); d["status"] != "dismissed" {
		t.Fatalf("classement %v", d)
	}
	audience(promoPost["id"].(string), map[*account]bool{&bob: true})

	// Signalement d'un commentaire : masqué pour tous sauf son auteur.
	daveComment := s.call(dave.token, "POST", "/posts/"+everyone+"/comments", `{"body":"Commentaire limite"}`, 201, "")["id"].(string)
	s.call(alice.token, "POST", "/reports", fmt.Sprintf(`{"comment_id":%q,"reason":"Hors sujet"}`, daveComment), 201, "")
	var commentReport string
	for _, f := range s.get(carol.token, "/moderation/reports")["items"].([]any) {
		if f.(object)["target_kind"] == "comment" {
			commentReport = f.(object)["id"].(string)
		}
	}
	s.call(carol.token, "POST", "/moderation/reports/"+commentReport+"/decision", `{"decision":"hide","note":"Hors sujet"}`, 200, "")
	if c := s.get(alice.token, "/posts/"+everyone+"/comments")["items"].([]any); len(c) != 0 {
		t.Fatalf("commentaire masqué encore visible %v", c)
	}
	if c := s.get(dave.token, "/posts/"+everyone+"/comments")["items"].([]any); len(c) != 1 || c[0].(object)["hidden"] != true {
		t.Fatalf("commentaire masqué pour son auteur %v", c)
	}
	s.call(alice.token, "POST", "/reports", fmt.Sprintf(`{"comment_id":%q,"reason":"Encore"}`, daveComment), 404, "not_found")
	s.verify(`SELECT count(*)=1 FROM studysen.social_events WHERE action='comment.hidden' AND resource_id=$1`, daveComment)
	if roles := s.get(admin.token, "/admin/roles")["items"].([]any); len(roles) != 4 {
		t.Fatalf("rôles actifs %v", roles)
	}
	s.call(carol.token, "GET", "/admin/roles", "", 403, "global_admin_required")

	// Suppression, club désactivé et budget anti-abus.
	s.call(bob.token, "DELETE", "/posts/"+official["id"].(string), "", 403, "publisher_required")
	s.call(alice.token, "DELETE", "/posts/"+promoPost["id"].(string), "", 204, "")
	audience(promoPost["id"].(string), map[*account]bool{&alice: false, &bob: false})
	s.exec(`UPDATE studysen.clubs SET deactivated_at=now(), deactivated_by=$2, deactivation_reason='test' WHERE id=$1`, club, admin.id)
	audience(everyone, map[*account]bool{&dave: false, &pres: false})
	s.exec(`UPDATE studysen.clubs SET deactivated_at=NULL, deactivated_by=NULL, deactivation_reason=NULL WHERE id=$1`, club)
	s.exec(`INSERT INTO studysen.posts (author_kind,author_id,campus_id,posted_by,audience,body)
		SELECT 'student',$1,$2,$1,'campus','rafale' FROM generate_series(1,20)`, dave.id, south)
	s.call(dave.token, "POST", "/posts", `{"body":"Une de trop"}`, 429, "rate_limited")
}
