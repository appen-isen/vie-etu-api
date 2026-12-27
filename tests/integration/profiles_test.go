//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"
	"github.com/pb33f/libopenapi"
	validator "github.com/pb33f/libopenapi-validator"
	"github.com/pb33f/libopenapi-validator/config"

	"appen/vie-etu-api/api"
)

type suite struct {
	t      *testing.T
	ctx    context.Context
	db     *pgx.Conn
	v      validator.Validator
	client http.Client
	base   string
}

func setup(t *testing.T) *suite {
	t.Helper()
	ctx := t.Context()
	dir := os.Getenv("STUDYSEN_TEST_DIR")
	if dir == "" {
		t.Fatal("utiliser make test-integration")
	}
	env, err := godotenv.Read(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := pgx.ParseConfig(env["GOOSE_DBSTRING"])
	if err != nil || cfg.Host != "127.0.0.1" || cfg.User != "studysen_migrator" || cfg.Database != "studysen" {
		t.Fatal("base hors du projet jetable")
	}
	db, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal("connexion de recette impossible")
	}
	t.Cleanup(func() {
		if err := db.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	var marker int
	if err := db.QueryRow(ctx, "SELECT id FROM studysen.fixture").Scan(&marker); err != nil || marker != 42 {
		t.Fatal("marqueur de la base éphémère absent")
	}
	doc, err := libopenapi.NewDocument([]byte(api.OpenAPI))
	if err != nil {
		t.Fatal(err)
	}
	v, errs := validator.NewValidator(doc, config.WithFormatAssertions(), config.WithRejectUndeclaredRequestBody())
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	t.Cleanup(v.Release)
	return &suite{t: t, ctx: ctx, db: db, v: v, client: http.Client{Timeout: 5 * time.Second},
		base: "http://127.0.0.1:" + os.Getenv("HTTP_PORT") + "/v1"}
}

func (s *suite) exec(query string, args ...any) {
	s.t.Helper()
	if _, err := s.db.Exec(s.ctx, query, args...); err != nil {
		s.t.Fatal(err)
	}
}

func (s *suite) verify(query string, args ...any) {
	s.t.Helper()
	var ok bool
	if err := s.db.QueryRow(s.ctx, query, args...).Scan(&ok); err != nil || !ok {
		s.t.Fatalf("invariant PostgreSQL non satisfait %s (%v)", query, err)
	}
}

func (s *suite) id(query string, args ...any) string {
	s.t.Helper()
	var id string
	if err := s.db.QueryRow(s.ctx, query, args...).Scan(&id); err != nil {
		s.t.Fatal(err)
	}
	return id
}

type account struct {
	id, subject, token string
}

func (s *suite) account() account {
	id := s.id("INSERT INTO studysen.users (email_verified_at) VALUES (now()) RETURNING id::text")
	return account{id, s.id("SELECT gen_random_uuid()::text"), s.session(id, 0)}
}

func (s *suite) session(id string, age int) string {
	secret := make([]byte, 32)
	rand.Read(secret)
	hash := sha256.Sum256(secret)
	s.exec(`INSERT INTO studysen.sessions (user_id,access_hash,security_version,authenticated_at,
		access_expires_at,idle_expires_at,absolute_expires_at)
		VALUES ($1,$2,1,now()-make_interval(mins=>$3),now()+interval '10 minutes',
			now()+interval '7 days',now()+interval '30 days')`, id, hash[:], age)
	return base64.RawURLEncoding.EncodeToString(secret)
}

type exchange struct {
	status      int
	body        []byte
	header      http.Header
	withContext bool
	err         error
}

// Le réseau peut être sollicité en parallèle. Valider le contrat ensuite
// dans la goroutine du test pour pouvoir rapporter chaque refus.
func (s *suite) send(token, method, path, body string) exchange {
	return s.request(token, "", method, path, body)
}

func (s *suite) request(token, binding, method, path, body string) exchange {
	req, err := http.NewRequestWithContext(s.ctx, method, s.base+path, strings.NewReader(body))
	if err != nil {
		return exchange{err: err}
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if binding != "" {
		req.Header.Set("X-Studysen-Context", binding)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return exchange{err: err}
	}
	data, err := io.ReadAll(resp.Body)
	if closeErr := resp.Body.Close(); closeErr != nil {
		return exchange{err: closeErr}
	}
	return exchange{resp.StatusCode, data, resp.Header, binding != "", err}
}

type object = map[string]any

func (s *suite) check(x exchange, method, path, body string, status int, code string) object {
	s.t.Helper()
	if x.err != nil || x.status != status || x.header.Get("Cache-Control") != "no-store" {
		s.t.Fatalf("%s %s: %v, statut %d attendu %d", method, path, x.err, x.status, status)
	}
	req, err := http.NewRequestWithContext(s.ctx, method, s.base+path, strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	if !strings.HasPrefix(path, "/auth/email/") {
		req.Header.Set("Authorization", "Bearer "+strings.Repeat("A", 43))
	}
	if x.withContext {
		req.Header.Set("X-Studysen-Context", strings.Repeat("B", 43))
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp := &http.Response{StatusCode: x.status, Header: x.header, Body: io.NopCloser(bytes.NewReader(x.body)), ContentLength: int64(len(x.body))}
	if ok, issues := s.v.ValidateHttpRequestResponse(req, resp); !ok {
		s.t.Fatalf("%s %s hors contrat, %d anomalie(s)", method, path, len(issues))
	}
	if status == 204 {
		if len(x.body) != 0 {
			s.t.Fatal("réponse 204 avec corps")
		}
		return nil
	}
	var result object
	if err := json.Unmarshal(x.body, &result); err != nil {
		s.t.Fatal(err)
	}
	if code != "" && (result["code"] != code || result["request_id"] != x.header.Get("X-Request-ID")) {
		s.t.Fatalf("erreur %v, attendu %s", result, code)
	}
	return result
}

func (s *suite) call(token, method, path, body string, status int, code string) object {
	s.t.Helper()
	return s.check(s.send(token, method, path, body), method, path, body, status, code)
}

func (s *suite) get(token, path string) object {
	s.t.Helper()
	return s.call(token, "GET", path, "", 200, "")
}

func (s *suite) patch(a account, body string) object {
	s.t.Helper()
	result := s.call(a.token, "PATCH", "/me", body, 200, "")
	if result["id"] != a.id || result["onboarding_required"] != false {
		s.t.Fatalf("titulaire ou inscription incohérents %v", result)
	}
	return result
}

type pair struct{ campus, promotion string }

func (p pair) change() string {
	return fmt.Sprintf(`{"campus_id":%q,"promotion_id":%q}`, p.campus, p.promotion)
}

func (p pair) profile(name string) string {
	return fmt.Sprintf(`{"pseudonym":%q,"first_name":"Éloïse","last_name":"CanariProfil",`, name) + p.change()[1:]
}

const reviewer = "2b86ae1e-abd1-4aba-8a4c-a8eee798e3f2"

func (s *suite) review(a account, profile object, p pair, approve, expected bool) {
	s.t.Helper()
	req := profile["declaration"].(object)["request_id"]
	_, err := s.db.Exec(s.ctx, `SELECT studysen.review_affiliation($1,$2,$3,$4,$5,$6,now()+interval '1 day',$7)`,
		reviewer, a.id, req, a.subject, p.campus, p.promotion, approve)
	if (err == nil) != expected {
		s.t.Fatalf("décision valide attendue %t, erreur %v", expected, err)
	}
}

func TestProfiles(t *testing.T) {
	s := setup(t)
	s.verify(`SELECT NOT has_column_privilege('studysen_api','studysen.users','id','UPDATE')
		AND NOT has_table_privilege('studysen_api','studysen.sessions','INSERT')
		AND NOT has_table_privilege('studysen_api','studysen.student_identities','SELECT,INSERT,UPDATE,DELETE')
		AND NOT has_column_privilege('studysen_api','studysen.affiliation_requests','status','INSERT,UPDATE')
		AND NOT has_table_privilege('studysen_api','studysen.security_audit_events','SELECT,UPDATE,DELETE')
		AND NOT has_function_privilege('studysen_api',
		'studysen.review_affiliation(uuid,uuid,uuid,uuid,uuid,uuid,timestamptz,boolean)','EXECUTE')`)
	a, b, c := s.account(), s.account(), s.account()
	empty := s.id("INSERT INTO studysen.users (email_verified_at) VALUES (now()) RETURNING id::text")
	if _, err := s.db.Exec(s.ctx, "UPDATE studysen.users SET id=gen_random_uuid() WHERE id=$1", empty); err == nil {
		t.Fatal("modification de l’identité autorisée")
	}
	if len(s.get(a.token, "/campuses")["items"].([]any)) != 0 {
		t.Fatal("données de démonstration dans les migrations")
	}
	create := func(name string) pair {
		campus := s.id("INSERT INTO studysen.campuses (name) VALUES ($1) RETURNING id::text", name)
		promotion := s.id("INSERT INTO studysen.promotions (campus_id,name) VALUES ($1,'Groupe test') RETURNING id::text", campus)
		return pair{campus, promotion}
	}
	north, south := create("Alpha"), create("Beta")
	s.exec("INSERT INTO studysen.campuses (name) VALUES ('Gamma')")
	campuses := s.get(a.token, "/campuses")["items"].([]any)
	if len(campuses) != 3 || campuses[0].(object)["id"] != north.campus ||
		campuses[0].(object)["promotions"].([]any)[0].(object)["id"] != north.promotion ||
		len(campuses[2].(object)["promotions"].([]any)) != 0 {
		t.Fatalf("référentiel incohérent %v", campuses)
	}
	me := s.get(a.token, "/me")
	if me["id"] != a.id || me["onboarding_required"] != true || me["affiliation"] != nil || me["declaration"] != nil {
		t.Fatalf("état initial %v", me)
	}
	s.call(a.token, "GET", "/students", "", 403, "onboarding_required")
	s.call(a.token, "PATCH", "/me", `{"pseudonym":"demo"}`, 400, "incomplete_profile")
	s.call(a.token, "PATCH", "/me", pair{north.campus, south.promotion}.profile("demo"), 400, "invalid_affiliation")
	if s.get(a.token, "/me")["pseudonym"] != nil {
		t.Fatal("pseudonyme réservé après annulation")
	}

	// Deux comptes, deux connexions et une seule réservation sans distinction de casse.
	ready := make(chan struct{})
	results := make(chan exchange, 1)
	go func() {
		<-ready
		results <- s.send(b.token, "PATCH", "/me", north.profile("DEMO"))
	}()
	close(ready)
	first := s.send(a.token, "PATCH", "/me", north.profile("Demo"))
	second := <-results
	one, two := "Demo", "DEMO"
	if first.status == 409 {
		a, b, first, second, one, two = b, a, second, first, two, one
	}
	created := s.check(first, "PATCH", "/me", north.profile(one), 200, "")
	s.check(second, "PATCH", "/me", north.profile(two), 409, "pseudonym_taken")
	s.verify("SELECT count(*)=1 FROM studysen.users WHERE pseudonym_key='demo'")
	if s.get(b.token, "/me")["onboarding_required"] != true || created["affiliation"] != nil ||
		created["declaration"].(object)["status"] != "pending" || created["onboarding_required"] != false {
		t.Fatal("collision ou déclaration incorrecte")
	}
	s.call(a.token, "GET", "/students/"+b.id, "", 403, "verification_required")
	s.review(a, created, south, true, false)
	s.review(a, created, north, true, true)
	s.review(a, created, north, true, false)
	other := s.patch(b, north.profile("Demo_2"))
	duplicate := b
	duplicate.subject = a.subject
	s.review(duplicate, other, north, true, false)
	s.review(b, other, north, true, true)
	s.review(c, s.patch(c, south.profile("Demo3")), south, true, true)
	s.privacy(a, b, c, north, south)
	s.permissionFailures(a, north)
	s.quota(a)
	s.expiryDuringLock()
	s.lifecycle(a, b, c)
}

func (s *suite) privacy(a, b, c account, north, south pair) {
	t := s.t
	detail := "/students/" + b.id
	hidden := func(reader account) {
		t.Helper()
		s.call(reader.token, "GET", detail, "", 404, "not_found")
		if len(s.get(reader.token, "/students?q=demo_")["items"].([]any)) != 0 {
			t.Fatal("profil invisible divulgué dans la liste")
		}
	}
	hidden(c)
	s.call(a.token, "GET", "/students/"+c.id, "", 404, "not_found")
	s.call(a.token, "GET", "/students/"+reviewer, "", 404, "not_found")
	checkPrivate := func(p object) {
		t.Helper()
		for _, k := range []string{"first_name", "last_name", "promotion_id", "declaration", "email", "email_verified", "subject_id", "clubs"} {
			if _, ok := p[k]; ok {
				t.Fatalf("champ privé %s exposé", k)
			}
		}
	}
	checkPrivate(s.get(a.token, detail))
	page := s.get(a.token, "/students?limit=1&q=DEMo")
	items := page["items"].([]any)
	cursor := page["next_cursor"].(string)
	if len(items) != 1 || items[0].(object)["id"] != cursor {
		t.Fatalf("première page incohérente %v", page)
	}
	checkPrivate(items[0].(object))
	page = s.get(a.token, "/students?limit=1&q=DEMo&cursor="+cursor)
	items = page["items"].([]any)
	if len(items) != 1 || items[0].(object)["id"].(string) <= cursor || page["next_cursor"] != nil {
		t.Fatalf("seconde page incohérente %v", page)
	}
	checkPrivate(items[0].(object))
	s.call(b.token, "PATCH", "/me", `{"pseudonym":"demo","visible":false}`, 409, "pseudonym_taken")
	if s.get(b.token, "/me")["visible"] != true {
		t.Fatal("écriture partielle après collision")
	}
	s.patch(b, `{"first_name":"Élie","last_name":"Fictif","bio":"CanariBio","avatar":"🌱","show_name":true,"show_promotion":true}`)
	visible := s.get(a.token, detail)
	if visible["first_name"] != "Élie" || visible["last_name"] != "Fictif" || visible["avatar"] != "🌱" ||
		visible["promotion_id"] != north.promotion || visible["bio"] != "CanariBio" || visible["pseudonym"] != "Demo_2" {
		t.Fatalf("édition partielle incorrecte %v", visible)
	}
	s.patch(b, `{"visible":false}`)
	hidden(a)
	s.patch(b, `{"visible":true,"bio":"","avatar":"","show_name":false}`)
	pending := s.patch(b, south.change())
	if pending["affiliation"].(object)["campus_id"] != north.campus ||
		pending["declaration"].(object)["campus_id"] != south.campus ||
		s.get(a.token, detail)["promotion_id"] != north.promotion {
		t.Fatalf("une déclaration a modifié les droits %v", pending)
	}
	hidden(c)
	s.review(b, pending, south, false, true)
	if s.get(b.token, "/me")["declaration"].(object)["status"] != "rejected" {
		t.Fatal("refus non enregistré")
	}
	stale := s.patch(b, south.change())
	current := s.patch(b, south.change())
	s.review(b, stale, south, true, false)
	wrong := b
	wrong.subject = s.id("SELECT gen_random_uuid()::text")
	s.review(wrong, current, south, true, false)
	request := current["declaration"].(object)["request_id"]
	for _, denied := range []struct {
		actor  string
		expiry time.Duration
	}{
		{b.id, time.Hour},
		{reviewer, -time.Hour},
	} {
		_, err := s.db.Exec(s.ctx, `SELECT studysen.review_affiliation(
			$1,$2,$3,$4,$5,$6,now()+$7::interval,true)`,
			denied.actor, b.id, request, b.subject, south.campus, south.promotion, denied.expiry)
		if err == nil {
			t.Fatal("auto-approbation ou preuve périmée acceptée")
		}
		s.verify(`SELECT status='pending' AND a.campus_id=$2 AND a.promotion_id=$3
			FROM studysen.affiliation_requests r JOIN studysen.active_affiliations a USING(user_id)
			WHERE r.request_id=$1`, request, north.campus, north.promotion)
	}
	s.review(b, current, south, true, true)
	hidden(a)
	s.call(b.token, "GET", "/students/"+a.id, "", 404, "not_found")
	if p := s.get(c.token, detail); p["promotion_id"] != south.promotion || p["first_name"] != nil || p["bio"] != "" || p["avatar"] != "" {
		t.Fatalf("visibilité après transfert %v", p)
	}
	newPromotion := s.id("INSERT INTO studysen.promotions (campus_id,name) VALUES ($1,'Groupe 2') RETURNING id::text", south.campus)
	change := pair{south.campus, newPromotion}
	s.review(b, s.patch(b, change.change()), change, true, true)
	if s.get(c.token, detail)["promotion_id"] != newPromotion {
		t.Fatal("changement de promotion non appliqué")
	}
	s.exec("UPDATE studysen.student_identities SET revoked_at=now() WHERE user_id=$1", b.id)
	hidden(c)
	s.call(b.token, "GET", "/students", "", 403, "verification_required")
	s.exec(`UPDATE studysen.student_identities SET revoked_at=NULL, verified_at=now()-interval '2 days',
		valid_until=now()-interval '1 second' WHERE user_id=$1`, b.id)
	hidden(c)
	if s.get(b.token, "/me")["affiliation"] != nil {
		t.Fatal("attestation périmée encore active")
	}
	s.review(b, s.patch(b, south.change()), south, true, true)
}

func (s *suite) lifecycle(a, b, c account) {
	old := s.session(b.id, 6)
	s.call(old, "DELETE", "/me", `{"confirm":true}`, 403, "reauthentication_required")
	s.call(old, "POST", "/me/deactivation", `{"confirm":true}`, 403, "reauthentication_required")
	s.call(b.token, "POST", "/me/deactivation", `{"confirm":true}`, 204, "")
	s.verify("SELECT count(*)=2 AND bool_and(revoked_at IS NOT NULL) FROM studysen.sessions WHERE user_id=$1", b.id)
	s.verify("SELECT suspended_at IS NOT NULL AND security_version=2 FROM studysen.users WHERE id=$1", b.id)
	s.call(old, "GET", "/me", "", 401, "invalid_proof")
	s.call(b.token, "GET", "/me", "", 401, "invalid_proof")
	s.call(c.token, "GET", "/students/"+b.id, "", 404, "not_found")
	s.call(a.token, "PATCH", "/me", `{"pseudonym":"demo_2"}`, 409, "pseudonym_taken")

	other := s.session(c.id, 0)
	s.call(c.token, "DELETE", "/me", `{"confirm":true}`, 204, "")
	s.call(other, "GET", "/me", "", 401, "invalid_proof")
	s.call(c.token, "GET", "/me", "", 401, "invalid_proof")
	s.verify(`SELECT NOT EXISTS(SELECT FROM studysen.users WHERE id=$1)
		AND NOT EXISTS(SELECT FROM studysen.profiles WHERE user_id=$1)
		AND NOT EXISTS(SELECT FROM studysen.profile_quota WHERE user_id=$1)
		AND NOT EXISTS(SELECT FROM studysen.sessions WHERE user_id=$1)
		AND NOT EXISTS(SELECT FROM studysen.student_identities WHERE user_id=$1)
		AND NOT EXISTS(SELECT FROM studysen.affiliation_requests WHERE user_id=$1)`, c.id)
	s.verify(`SELECT count(*)=1 FROM studysen.security_audit_events WHERE action='account.deleted'
		AND actor_id=$1 AND user_id=$1`, c.id)
	s.verify(`SELECT count(DISTINCT action)=4 FROM studysen.security_audit_events WHERE user_id=$1`, b.id)
	s.patch(a, `{"pseudonym":"Demo3"}`)

	s.call(strings.Repeat("Z", 42)+"A", "GET", "/me", "", 401, "invalid_proof")
	for _, change := range []string{
		"security_version=2", "revoked_at=now()",
		"authenticated_at=now()-interval '10 minutes', access_expires_at=now()",
		"authenticated_at=now()-interval '10 minutes', idle_expires_at=now()",
		"authenticated_at=now()-interval '10 minutes', idle_expires_at=now(), access_expires_at=now(), absolute_expires_at=now()",
	} {
		s.exec("UPDATE studysen.sessions SET "+change+" WHERE user_id=$1", a.id)
		s.call(a.token, "GET", "/me", "", 401, "invalid_proof")
		s.exec("DELETE FROM studysen.sessions WHERE user_id=$1", a.id)
		a.token = s.session(a.id, 0)
	}
	s.exec("UPDATE studysen.users SET security_version=security_version+1 WHERE id=$1", a.id)
	s.call(a.token, "PATCH", "/me", `{"visible":false}`, 401, "invalid_proof")
	s.verify("SELECT visible FROM studysen.profiles WHERE user_id=$1", a.id)
}

// Une permission manquante ou un journal en panne ne doit ni divulguer
// les données via un repli ni laisser une modification partielle.
func (s *suite) permissionFailures(a account, north pair) {
	const patch = `{"pseudonym":"retrait","visible":false}`
	const confirm = `{"confirm":true}`
	const audit = "INSERT (actor_id,user_id,action,request_id) ON studysen.security_audit_events"
	before := s.get(a.token, "/me")["declaration"].(object)["request_id"]
	for _, tc := range []struct{ privilege, method, path, body string }{
		{"SELECT ON studysen.campuses", "GET", "/campuses", ""},
		{"SELECT ON studysen.active_affiliations", "GET", "/students", ""},
		{"SELECT ON studysen.profiles", "PATCH", "/me", patch},
		{"INSERT ON studysen.profile_quota", "GET", "/students", ""},
		{"UPDATE (pseudonym) ON studysen.users", "PATCH", "/me", patch},
		{"UPDATE (visible) ON studysen.profiles", "PATCH", "/me", patch},
		{"DELETE ON studysen.affiliation_requests", "PATCH", "/me", north.change()},
		{"INSERT (user_id) ON studysen.affiliation_requests", "PATCH", "/me", north.change()},
		{"UPDATE (security_version) ON studysen.users", "POST", "/me/deactivation", confirm},
		{"DELETE ON studysen.users", "DELETE", "/me", confirm},
		{audit, "PATCH", "/me", patch},
		{audit, "POST", "/me/deactivation", confirm},
		{audit, "DELETE", "/me", confirm},
	} {
		s.exec("REVOKE " + tc.privilege + " FROM studysen_api")
		s.call(a.token, tc.method, tc.path, tc.body, 503, "unavailable")
		s.exec("GRANT " + tc.privilege + " TO studysen_api")
	}
	p := s.get(a.token, "/me")
	if p["visible"] != true || !strings.EqualFold(p["pseudonym"].(string), "demo") ||
		p["declaration"].(object)["request_id"] != before {
		s.t.Fatal("écriture maintenue après refus SQL")
	}
}

// Le client entre dans son SELECT avant l'expiration. L'observation du verrou
// évite de déduire l'ordre des transactions d'une temporisation arbitraire.
func (s *suite) expiryDuringLock() {
	a := s.account()
	s.exec("BEGIN")
	s.exec("SELECT FROM studysen.sessions WHERE user_id=$1 FOR UPDATE", a.id)
	result := make(chan exchange, 1)
	const body = `{"confirm":true}`
	go func() { result <- s.send(a.token, "DELETE", "/me", body) }()
	s.waitForBlock()
	s.exec("UPDATE studysen.sessions SET access_expires_at=clock_timestamp() WHERE user_id=$1", a.id)
	s.exec("COMMIT")
	s.check(<-result, "DELETE", "/me", body, 401, "invalid_proof")
	s.verify("SELECT EXISTS(SELECT FROM studysen.users WHERE id=$1)", a.id)
}

func (s *suite) quota(a account) {
	s.exec("UPDATE studysen.profile_quota SET attempts=59, started_at=now() WHERE user_id=$1", a.id)
	second := s.session(a.id, 0)
	s.call(a.token, "PATCH", "/me", `{"pseudonym":"demo_2"}`, 409, "pseudonym_taken")
	for _, path := range []string{"/students", "/students/" + a.id} {
		reply := s.send(second, "GET", path, "")
		s.check(reply, "GET", path, "", 429, "rate_limited")
		if reply.header.Get("Retry-After") != "60" {
			s.t.Fatal("délai de reprise absent")
		}
	}
	s.call(second, "PATCH", "/me", `{"visible":false}`, 429, "rate_limited")
	if s.get(a.token, "/me")["visible"] != true {
		s.t.Fatal("modification malgré la limite")
	}
	s.exec("UPDATE studysen.profile_quota SET started_at=now()-interval '1 minute' WHERE user_id=$1", a.id)
	s.get(second, "/students")
	s.verify("SELECT attempts=1 FROM studysen.profile_quota WHERE user_id=$1", a.id)
}

func (s *suite) waitForBlock() {
	deadline := time.Now().Add(2 * time.Second)
	for {
		var blocked bool
		err := s.db.QueryRow(s.ctx, `SELECT EXISTS (SELECT FROM pg_stat_activity
			WHERE pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&blocked)
		if err != nil || time.Now().After(deadline) {
			s.t.Fatalf("attente du verrou non observée: %v", err)
		}
		if blocked {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
}
