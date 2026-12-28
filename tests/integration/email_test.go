//go:build integration

package integration_test

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/identity"
)

const (
	challenges  = "/auth/email/challenges"
	verifyEmail = "/auth/email/verify"
)

type login struct {
	secret, hash, id, otp, link string
}

func newLogin() login {
	raw := make([]byte, 32)
	rand.Read(raw)
	sum := sha256.Sum256(raw)
	return login{secret: base64.RawURLEncoding.EncodeToString(raw), hash: base64.RawURLEncoding.EncodeToString(sum[:])}
}

func (l login) request(local string) string {
	return fmt.Sprintf(`{"email":"%s@CAMPUS.example.test","context_hash":%q}`, local, l.hash)
}

func (l login) proof(useLink bool) string {
	begin := fmt.Sprintf(`{"challenge_id":%q,"context_secret":%q,`, l.id, l.secret)
	if useLink {
		return begin + fmt.Sprintf(`"confirmed":true,"link_token":%q}`, l.link)
	}
	return begin + fmt.Sprintf(`"otp":%q}`, l.otp)
}

func (s *suite) mail(path string, value any) {
	s.t.Helper()
	req, err := http.NewRequestWithContext(s.ctx, "GET", "http://127.0.0.1:"+os.Getenv("MAILPIT_HTTP_PORT")+"/api/v1/"+path, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			s.t.Error(err)
		}
	}()
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(value) != nil {
		s.t.Fatal("réponse Mailpit invalide")
	}
}

func (s *suite) mailList() []struct{ ID string } {
	var list struct{ Messages []struct{ ID string } }
	s.mail("messages", &list)
	return list.Messages
}

func (s *suite) issue(local string) login {
	s.t.Helper()
	n := len(s.mailList())
	l := newLogin()
	accepted := s.call("", "POST", challenges, l.request(local), 202, "")
	l.id = accepted["challenge_id"].(string)
	list := s.mailList()
	if len(list) != n+1 || accepted["resend_after"] != float64(60) || accepted["otp_expires_in"] != float64(300) ||
		accepted["link_expires_in"] != float64(600) {
		s.t.Fatal("envoi ou délais inattendus")
	}
	var m struct {
		Text string
		To   []struct{ Address string }
	}
	s.mail("message/"+list[0].ID, &m)
	code := regexp.MustCompile(`Code Studysen : ([0-9]{6})\b`).FindStringSubmatch(m.Text)
	link := regexp.MustCompile(`https://login\.studysen\.example\.test/auth/email#challenge_id=([0-9a-f-]+)&link_token=([A-Za-z0-9_-]{43})`).FindStringSubmatch(m.Text)
	if len(m.To) != 1 || m.To[0].Address != local+"@campus.example.test" || len(code) != 2 || len(link) != 3 || link[1] != l.id ||
		strings.Contains(m.Text, l.secret) || strings.Contains(m.Text, l.hash) {
		s.t.Fatal("destinataire, contenu ou domaine incorrect")
	}
	l.otp, l.link = code[1], link[2]
	raw, err := base64.RawURLEncoding.Strict().DecodeString(l.link)
	if err != nil {
		s.t.Fatal("lien non canonique")
	}
	sum := sha256.Sum256(raw)
	s.verify(`SELECT link_hash=$2 AND octet_length(otp_hmac)=32 AND delivered_at IS NOT NULL AND failed_attempts=0
		FROM studysen.auth_challenges WHERE id=$1`, l.id, sum[:])
	return l
}

func (s *suite) continueProfile(l login, token, method, path, body string, status int, code string) object {
	s.t.Helper()
	return s.check(s.request(token, l.secret, method, path, body), method, path, body, status, code)
}

func TestEmailOnboarding(t *testing.T) {
	s := setup(t)
	l := s.issue("Pilote")
	s.verify("SELECT NOT EXISTS(SELECT FROM studysen.users u JOIN studysen.auth_challenges c USING(email_hmac) WHERE c.id=$1)", l.id)
	for _, method := range []string{"GET", "HEAD"} {
		landing := strings.TrimSuffix(s.base, "/v1") + "/auth/email#challenge_id=" + l.id + "&link_token=" + l.link
		req, err := http.NewRequestWithContext(s.ctx, method, landing, nil)
		if err != nil {
			t.Fatal("construction du lien")
		}
		req.Host = "login.studysen.example.test"
		resp, err := s.client.Do(req)
		if err != nil {
			t.Fatal("lecture du lien impossible")
		}
		if err := resp.Body.Close(); err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 404 || resp.Header.Get("Location") != "" {
			t.Fatal("redirection ou consommation du lien")
		}
		for _, path := range []string{verifyEmail, challenges, "/auth/email"} {
			x := s.send("", method, path, "")
			if x.err != nil || (x.status != 404 && x.status != 405) {
				t.Fatalf("lecture active %s %s", method, path)
			}
		}
	}
	s.verify("SELECT consumed_at IS NULL AND invalidated_at IS NULL FROM studysen.auth_challenges WHERE id=$1", l.id)
	wrong := l
	wrong.secret = newLogin().secret
	s.call("", "POST", verifyEmail, wrong.proof(false), 401, "invalid_proof")
	wrong = l
	wrong.link = newLogin().secret
	s.call("", "POST", verifyEmail, wrong.proof(true), 401, "invalid_proof")
	s.verify("SELECT failed_attempts=0 FROM studysen.auth_challenges WHERE id=$1", l.id)
	result := s.call("", "POST", verifyEmail, l.proof(true), 200, "")
	if result["profile_required"] != true || result["can_register_passkey"] != false {
		t.Fatal("étapes de première connexion incohérentes")
	}
	token := result["continuation_token"].(string)
	s.call("", "POST", verifyEmail, l.proof(false), 401, "invalid_proof")
	s.call("", "POST", verifyEmail, l.proof(true), 401, "invalid_proof")
	s.call(token, "GET", "/me", "", 401, "invalid_proof")
	s.continueProfile(newLogin(), token, "GET", "/me", "", 401, "invalid_proof")
	me := s.continueProfile(l, token, "GET", "/me", "", 200, "")
	id := me["id"].(string)
	if me["email_verified"] != true || me["onboarding_required"] != true || me["affiliation"] != nil {
		t.Fatal("état privé incorrect")
	}
	s.verify(`SELECT email_key_version=1 AND octet_length(email_hmac)=32 AND
		NOT EXISTS (SELECT FROM studysen.sessions WHERE user_id=$1) FROM studysen.users WHERE id=$1`, id)
	campus := s.id("INSERT INTO studysen.campuses(name) VALUES ('Recette IAM') RETURNING id::text")
	promotion := s.id("INSERT INTO studysen.promotions(campus_id,name) VALUES ($1,'Promotion IAM') RETURNING id::text", campus)
	defer func() {
		s.exec("DELETE FROM studysen.users WHERE id=$1", id)
		s.exec("DELETE FROM studysen.promotions WHERE id=$1", promotion)
		s.exec("DELETE FROM studysen.campuses WHERE id=$1", campus)
	}()
	p := pair{campus, promotion}
	catalog := s.continueProfile(l, token, "GET", "/campuses", "", 200, "")
	if len(catalog["items"].([]any)) == 0 {
		t.Fatal("référentiel vide")
	}
	s.continueProfile(l, token, "PATCH", "/me", `{"pseudonym":"azur"}`, 400, "incomplete_profile")
	me = s.continueProfile(l, token, "PATCH", "/me", p.profile("azur"), 200, "")
	if me["id"] != id || me["onboarding_required"] != false || me["affiliation"] != nil ||
		me["declaration"].(object)["status"] != "pending" {
		t.Fatal("onboarding incorrect")
	}
	s.continueProfile(l, token, "PATCH", "/me", `{"pseudonym":"azur2"}`, 200, "")
	for _, body := range []string{`{"visible":false}`, `{"show_name":true,"pseudonym":"public"}`, p.change()} {
		s.continueProfile(l, token, "PATCH", "/me", body, 403, "session_required")
	}
	s.verify(`SELECT visible AND NOT show_name AND pseudonym='azur2' AND request_id=$2
		FROM studysen.profiles p JOIN studysen.users u ON p.user_id=u.id
		JOIN studysen.affiliation_requests r ON r.user_id=p.user_id WHERE u.id=$1`, id, me["declaration"].(object)["request_id"])
	for _, path := range []string{"/students", "/students/" + id} {
		s.continueProfile(l, token, "GET", path, "", 401, "invalid_proof")
		s.call(token, "GET", path, "", 401, "invalid_proof")
	}
	s.continueProfile(l, token, "DELETE", "/me", `{"confirm":true}`, 401, "invalid_proof")
	s.continueProfile(l, token, "POST", "/me/deactivation", `{"confirm":true}`, 401, "invalid_proof")
	s.exec("UPDATE studysen.auth_challenges SET issued_at=now()-interval '10 minutes', expires_at=now() WHERE user_id=$1", id)
	s.continueProfile(l, token, "GET", "/me", "", 401, "invalid_proof")
	s.allowResend(l)
	second := s.issue("Pilote")
	result = s.call("", "POST", verifyEmail, second.proof(false), 200, "")
	secondToken := result["continuation_token"].(string)
	if result["profile_required"] != false || s.continueProfile(second, secondToken, "GET", "/me", "", 200, "")["id"] != id {
		t.Fatal("seconde connexion sans reprise du compte")
	}
	logs, err := os.ReadFile(filepath.Join(os.Getenv("STUDYSEN_TEST_DIR"), "api.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{token, secondToken, l.secret, l.hash, l.link, `"` + second.otp + `"`, second.secret, second.link} {
		if bytes.Contains(logs, []byte(secret)) {
			t.Fatal("secret dans les journaux")
		}
	}
	s.allowResend(second)
	pending := s.issue("Pilote")
	session := s.session(id, 0)
	s.continueProfile(second, session, "GET", "/me", "", 401, "invalid_proof")
	s.call(session, "POST", "/me/deactivation", `{"confirm":true}`, 204, "")
	s.continueProfile(second, secondToken, "GET", "/me", "", 401, "invalid_proof")
	s.call("", "POST", verifyEmail, pending.proof(true), 401, "invalid_proof")
	s.allowResend(pending)
	suspended := s.issue("Pilote")
	s.call("", "POST", verifyEmail, suspended.proof(false), 401, "invalid_proof")
	s.verify("SELECT count(*)=2 FROM studysen.security_audit_events WHERE action='email.verified' AND user_id=$1", id)
	s.exec("DELETE FROM studysen.users WHERE id=$1", id)
	s.call("", "POST", verifyEmail, suspended.proof(true), 401, "invalid_proof")
}

func (s *suite) allowResend(l login) {
	s.exec("UPDATE studysen.auth_challenges SET issued_at=now()-interval '2 minutes' WHERE id=$1", l.id)
}

func TestEmailControls(t *testing.T) {
	s := setup(t)
	l := s.issue("Refus")
	body := newLogin().request("Refus")
	resp := s.send("", "POST", challenges, body)
	s.check(resp, "POST", challenges, body, 429, "rate_limited")
	if resp.header.Get("Retry-After") == "" {
		t.Fatal("délai de renvoi absent")
	}
	for _, email := range []string{"a@İnfo.example.test", "a@example.test", "a@sub.campus.example.test", "a@campus.example.test.evil", "a..b@campus.example.test",
		" a@campus.example.test", "a+b@campus.example.test\r\nBcc: alt", "É@campus.example.test", strings.Repeat("x", 65) + "@campus.example.test"} {
		body, err := json.Marshal(object{"email": email, "context_hash": l.hash})
		if err != nil {
			t.Fatal(err)
		}
		if got := s.send("", "POST", challenges, string(body)); got.status != 400 {
			t.Fatalf("destination interdite, statut %d", got.status)
		}
	}
	for _, bad := range []string{
		strings.Replace(l.proof(true), "true", "false", 1),
		strings.Replace(l.proof(true), `"confirmed":true,`, "", 1),
		strings.Replace(l.proof(true), `"confirmed":true`, `"confirmed":true,"otp":"123456"`, 1),
		strings.Replace(l.proof(false), `"otp":"`+l.otp+`"`, `"otp":"12345"`, 1),
		strings.Replace(l.proof(false), l.id, "invalid", 1),
		strings.Replace(l.proof(false), l.secret, "invalid", 1),
		strings.Replace(l.proof(true), l.link, "invalid", 1),
		strings.Replace(l.proof(false), `"otp":"`+l.otp+`"`, `"otp":"ABCDEF"`, 1),
		strings.TrimSuffix(l.proof(false), "}") + `,"redirect":"https://evil.invalid"}`,
	} {
		if got := s.send("", "POST", verifyEmail, bad); got.status != 400 {
			t.Fatalf("corps incohérent, statut %d", got.status)
		}
	}
	if got := s.send("", "POST", verifyEmail+"?redirect=evil", l.proof(false)); got.status != 400 {
		t.Fatal("redirection acceptée")
	}
	if got := s.send("", "POST", challenges, strings.Replace(l.request("Refus"), l.hash, strings.Repeat("Z", 43), 1)); got.status != 400 {
		t.Fatal("empreinte non canonique acceptée")
	}
	unknown := l
	unknown.id = reviewer
	s.call("", "POST", verifyEmail, unknown.proof(false), 401, "invalid_proof")
	s.verify("SELECT failed_attempts=0 AND consumed_at IS NULL FROM studysen.auth_challenges WHERE id=$1", l.id)
	wrong := l
	wrong.otp = "000001"
	if l.otp == wrong.otp {
		wrong.otp = "000002"
	}
	for i := 1; i <= 5; i++ {
		s.call("", "POST", verifyEmail, wrong.proof(false), 401, "invalid_proof")
		s.verify("SELECT failed_attempts=$2 AND (invalidated_at IS NOT NULL)=($2=5) FROM studysen.auth_challenges WHERE id=$1", l.id, i)
	}
	s.call("", "POST", verifyEmail, l.proof(false), 401, "invalid_proof")
	s.call("", "POST", verifyEmail, l.proof(true), 401, "invalid_proof")

	old := s.issue("Renvoi")
	s.allowResend(old)
	current := s.issue("Renvoi")
	// Simuler un accusé SMTP négatif après un renvoi déjà accepté.
	s.exec("UPDATE studysen.auth_challenges SET delivered_at=NULL WHERE id=$1", old.id)
	if err := pgx.BeginFunc(s.ctx, s.db, func(tx pgx.Tx) error {
		return (identity.Delivery{ID: old.id}).RecordDelivery(s.ctx, tx, rand.Text(), false)
	}); err != nil {
		t.Fatal(err)
	}
	s.verify("SELECT invalidated_at IS NULL AND delivered_at IS NOT NULL FROM studysen.auth_challenges WHERE id=$1", current.id)
	s.call("", "POST", verifyEmail, old.proof(false), 401, "invalid_proof")
	s.call("", "POST", verifyEmail, old.proof(true), 401, "invalid_proof")
	s.exec("UPDATE studysen.auth_challenges SET issued_at=now()-interval '6 minutes',otp_expires_at=now() WHERE id=$1", current.id)
	s.call("", "POST", verifyEmail, current.proof(false), 401, "invalid_proof")
	s.call("", "POST", verifyEmail, current.proof(true), 200, "")
	expired := s.issue("Expiration")
	s.exec(`UPDATE studysen.auth_challenges SET issued_at=now()-interval '11 minutes',otp_expires_at=now()-interval '5 minutes',
		link_expires_at=now(),expires_at=now() WHERE id=$1`, expired.id)
	s.call("", "POST", verifyEmail, expired.proof(true), 401, "invalid_proof")
	s.call("", "POST", verifyEmail, expired.proof(false), 401, "invalid_proof")

	atomic := s.issue("Transaction")
	s.exec("REVOKE INSERT(challenge_id) ON studysen.security_audit_events FROM studysen_api")
	s.call("", "POST", verifyEmail, atomic.proof(false), 503, "unavailable")
	s.exec("GRANT INSERT(challenge_id) ON studysen.security_audit_events TO studysen_api")
	s.verify(`SELECT c.consumed_at IS NULL AND u.id IS NULL FROM studysen.auth_challenges c
		LEFT JOIN studysen.users u USING(email_hmac) WHERE c.id=$1`, atomic.id)
	s.call("", "POST", verifyEmail, atomic.proof(false), 200, "")
	s.verify(`SELECT NOT has_column_privilege('studysen_api','studysen.users','email_hmac','UPDATE')
		AND NOT has_table_privilege('studysen_api','studysen.auth_keyset','UPDATE,DELETE')
		AND NOT has_column_privilege('studysen_api','studysen.auth_challenges','context_hash','UPDATE')`)
}

func (s *suite) raceEmail(path, left, right string) (exchange, exchange) {
	start := make(chan struct{})
	done := make(chan exchange, 1)
	go func() { <-start; done <- s.send("", "POST", path, right) }()
	close(start)
	a := s.send("", "POST", path, left)
	return a, <-done
}

func TestEmailConcurrency(t *testing.T) {
	s := setup(t)
	l := s.issue("Course")
	left, right := l.proof(true), l.proof(false)
	a, b := s.raceEmail(verifyEmail, left, right)
	if a.status == 401 {
		a, b, left, right = b, a, right, left
	}
	s.check(a, "POST", verifyEmail, left, 200, "")
	s.check(b, "POST", verifyEmail, right, 401, "invalid_proof")
	s.verify(`SELECT count(*)=1 FROM studysen.users u JOIN studysen.auth_challenges c ON c.user_id=u.id
		WHERE u.email_hmac=(SELECT email_hmac FROM studysen.auth_challenges WHERE id=$1)
		AND c.purpose='continuation'`, l.id)
	s.verify("SELECT count(*)=1 FROM studysen.security_audit_events WHERE challenge_id=$1 AND action='email.verified'", l.id)

	before := len(s.mailList())
	left, right = newLogin().request("Simultane"), newLogin().request("Simultane")
	a, b = s.raceEmail(challenges, left, right)
	if a.status == 429 {
		a, b, left, right = b, a, right, left
	}
	s.check(a, "POST", challenges, left, 202, "")
	s.check(b, "POST", challenges, right, 429, "rate_limited")
	if len(s.mailList()) != before+1 {
		t.Fatal("deux messages pour une émission simultanée")
	}
}

func TestEmailLimits(t *testing.T) {
	s := setup(t)
	l := s.issue("Quota")
	s.allowResend(l)
	for _, dim := range []string{"send.ip", "send.context", "send.email", "verify.ip", "verify.context", "verify.email"} {
		path, body := challenges, l.request("Quota")
		if strings.HasPrefix(dim, "verify") {
			path, body = verifyEmail, l.proof(false)
			wrong := l
			wrong.link = newLogin().secret
			s.call("", "POST", verifyEmail, wrong.proof(true), 401, "invalid_proof")
		}
		s.exec(`UPDATE studysen.auth_rate_limits SET attempts=200,expires_at=now()+interval '1 minute' WHERE dimension=$1`, dim)
		resp := s.send("", "POST", path, body)
		s.check(resp, "POST", path, body, 429, "rate_limited")
		if resp.header.Get("Retry-After") == "" {
			t.Fatalf("délai absent pour %s", dim)
		}
		s.exec(`UPDATE studysen.auth_rate_limits SET expires_at=now() WHERE dimension=$1`, dim)
	}
	s.call("", "POST", verifyEmail, l.proof(false), 200, "")
}

func TestEmailDuringDeletion(t *testing.T) {
	s := setup(t)
	l := s.issue("Fermeture")
	s.call("", "POST", verifyEmail, l.proof(false), 200, "")
	s.allowResend(l)
	s.exec("BEGIN")
	s.exec("DELETE FROM studysen.users WHERE email_hmac=(SELECT email_hmac FROM studysen.auth_challenges WHERE id=$1)", l.id)
	body := newLogin().request("Fermeture")
	done := make(chan exchange, 1)
	go func() { done <- s.send("", "POST", challenges, body) }()
	s.waitForBlock()
	boundary := s.id("SELECT clock_timestamp()::text")
	s.exec("COMMIT")
	reply := s.check(<-done, "POST", challenges, body, 202, "")
	s.verify("SELECT issued_at >= $2::text::timestamptz FROM studysen.auth_challenges WHERE id=$1", reply["challenge_id"], boundary)
}

func TestEmailLockedOTP(t *testing.T) {
	s := setup(t)
	l := s.issue("Echeance")
	s.exec("BEGIN")
	s.exec("SELECT FROM studysen.auth_challenges WHERE id=$1 FOR UPDATE", l.id)
	body := l.proof(false)
	result := make(chan exchange, 1)
	go func() { result <- s.send("", "POST", verifyEmail, body) }()
	s.waitForBlock()
	s.exec("UPDATE studysen.auth_challenges SET otp_expires_at=clock_timestamp() WHERE id=$1", l.id)
	s.exec("COMMIT")
	s.check(<-result, "POST", verifyEmail, body, 401, "invalid_proof")
	s.call("", "POST", verifyEmail, l.proof(true), 200, "")
}

func TestEmailKeyBinding(t *testing.T) {
	s := setup(t)
	l := s.issue("JeuCles")
	var fingerprint []byte
	if err := s.db.QueryRow(s.ctx, "SELECT fingerprint FROM studysen.auth_keyset WHERE version=1").Scan(&fingerprint); err != nil {
		t.Fatal(err)
	}
	s.exec("UPDATE studysen.auth_keyset SET fingerprint=sha256(fingerprint) WHERE version=1")
	defer s.exec("UPDATE studysen.auth_keyset SET fingerprint=$1 WHERE version=1", fingerprint)
	s.call("", "POST", challenges, newLogin().request("Cles"), 503, "unavailable")
	s.call("", "POST", verifyEmail, l.proof(true), 503, "unavailable")
	s.verify("SELECT consumed_at IS NULL AND invalidated_at IS NULL FROM studysen.auth_challenges WHERE id=$1", l.id)
}
