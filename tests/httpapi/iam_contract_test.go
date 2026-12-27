package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/pb33f/libopenapi"
	validator "github.com/pb33f/libopenapi-validator"
	"github.com/pb33f/libopenapi-validator/config"

	"appen/vie-etu-api/api"
	"appen/vie-etu-api/internal/httpapi"
)

// Les échanges synthétiques de chaque lot suivent son document, y compris
// après déplacement du courriel vers le contrat servi.
func TestContractIAM(t *testing.T) {
	spec, err := os.ReadFile("../../api/iam.draft.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := libopenapi.NewDocument(spec)
	if err != nil {
		t.Fatal(err)
	}
	v, errs := validator.NewValidator(doc, config.WithFormatAssertions(), config.WithRejectUndeclaredRequestBody())
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	t.Cleanup(v.Release)
	if ok, problems := v.ValidateDocument(); !ok {
		t.Fatalf("OpenAPI IAM: %v", problems)
	}

	live, err := libopenapi.NewDocument([]byte(api.OpenAPI))
	if err != nil {
		t.Fatal(err)
	}
	email, errs := validator.NewValidator(live, config.WithFormatAssertions(), config.WithRejectUndeclaredRequestBody())
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	t.Cleanup(email.Release)
	contract := func(path string) validator.Validator {
		path = strings.TrimPrefix(path, "/v1")
		if strings.HasPrefix(path, "/auth/email/") || strings.HasPrefix(path, "/auth/sessions") ||
			strings.HasPrefix(path, "/me/sessions") {
			return email
		}
		return v
	}
	const (
		id           = "b63ef490-157d-4c0d-b97b-0f83283a44c9"
		token        = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		other        = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA"
		instant      = "2026-12-27T09:00:00Z"
		start        = `{"email":"demo@campus.example.test","context_hash":"` + token + `"}`
		accepted     = `{"challenge_id":"` + id + `","otp_expires_in":300,"link_expires_in":600,"resend_after":60}`
		proof        = `{"challenge_id":"` + id + `","context_secret":"` + other + `"`
		link         = `,"link_token":"` + token + `"`
		continuation = `{"continuation_token":"` + token + `","expires_at":"` + instant + `","profile_required":true,"can_register_passkey":true}`
		pair         = `{"session_id":"` + id + `","access_token":"` + token + `","refresh_token":"` + other + `",
			"access_expires_at":"2026-12-27T09:10:00Z","idle_expires_at":"2027-01-03T09:00:00Z","absolute_expires_at":"2027-01-26T09:00:00Z"}`
		key     = `{"id":"` + id + `","created_at":"` + instant + `","last_used_at":null}`
		options = `{"ceremony_id":"` + id + `","publicKey":{"challenge":"` + token + `","timeout":120000,`
		create  = options + `"rp":{"id":"example.test","name":"Démo"},"user":{"id":"ZGVtbw","name":"demo","displayName":"demo"},
			"pubKeyCredParams":[{"type":"public-key","alg":-7}],"authenticatorSelection":{"residentKey":"required","userVerification":"required"},
			"attestation":"none","excludeCredentials":[]}}`
		auth       = options + `"rpId":"example.test","userVerification":"required"}}`
		credential = `"ceremony_id":"` + id + `","credential":{"type":"public-key","id":"YQ","rawId":"YQ","clientExtensionResults":{},
			"response":{"clientDataJSON":"Yg",`
		assertion = credential + `"authenticatorData":"Yw","signature":"ZA","userHandle":"ZGVtbw"}}}`
		requestID = "AAAAAAAAAAAAAAAAAAAAAAAAAA"
	)
	request := func(method, path, body, auth string) *http.Request {
		req := httptest.NewRequestWithContext(t.Context(), method, "https://iam.example.invalid/v1"+path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if auth == "continuation" {
			req.Header.Set("X-Studysen-Context", other)
		}
		return req
	}
	checkResponse := func(t *testing.T, req *http.Request, status int, body string, wantValid bool) {
		t.Helper()
		rec := httptest.NewRecorder()
		rec.Header().Set("Cache-Control", "no-store")
		rec.Header().Set("X-Request-ID", requestID)
		if status == http.StatusTooManyRequests {
			rec.Header().Set("Retry-After", "60")
		}
		if status == http.StatusUnauthorized {
			rec.Header().Set("WWW-Authenticate", "Bearer")
		}
		if body != "" {
			rec.Header().Set("Content-Type", "application/json")
		}
		rec.WriteHeader(status)
		if body != "" {
			if _, err := rec.WriteString(body); err != nil {
				t.Fatal(err)
			}
		}
		resp := rec.Result()
		defer func() {
			if err := resp.Body.Close(); err != nil {
				t.Error(err)
			}
		}()
		if ok, issues := contract(req.URL.Path).ValidateHttpResponse(req, resp); ok != wantValid {
			t.Errorf("validité de la réponse = %t, attendu %t, erreurs %v", ok, wantValid, issues)
		}
	}

	for _, tc := range []struct {
		method, path, auth, body string
		status                   int
		reply                    string
	}{
		{"POST", "/auth/email/challenges", "", start, 202, accepted},
		{"POST", "/auth/email/challenges", "", start, 429, `{"code":"rate_limited","request_id":"` + requestID + `"}`},
		{"POST", "/auth/email/verify", "", proof + `,"otp":"001234"}`, 200, strings.Replace(continuation, `passkey":true`, `passkey":false`, 1)},
		{"POST", "/auth/email/verify", "", proof + link + `,"confirmed":true}`, 200, strings.Replace(continuation, `passkey":true`, `passkey":false`, 1)},
		{"GET", "/me/sessions", "session", "", 401, `{"code":"invalid_proof","request_id":"` + requestID + `"}`},
		{"POST", "/auth/sessions", "continuation", "", 201, pair},
		{"POST", "/auth/sessions/refresh", "", `{"refresh_token":"` + other + `"}`, 200, pair},
		{"GET", "/me/sessions", "session", "", 200, `{"items":[{"id":"` + id + `","current":true,"last_active_at":"` + instant + `","absolute_expires_at":"2027-01-26T09:00:00Z"}]}`},
		{"DELETE", "/me/sessions/" + id, "session", "", 204, ""},
		{"DELETE", "/me/sessions", "session", "", 204, ""},
		{"POST", "/me/passkeys/registration/options", "continuation", "", 200, create},
		{"POST", "/me/passkeys/registration/verify", "session", `{` + credential + `"attestationObject":"Yw"}}}`, 201, key},
		{"POST", "/auth/passkeys/options", "", `{"purpose":"login","context_hash":"` + token + `"}`, 200, auth},
		{"POST", "/auth/passkeys/options", "session", `{"purpose":"step_up","action":"users.suspend","target_id":"` + id + `"}`, 200, auth},
		{"POST", "/auth/passkeys/verify", "", `{"purpose":"login","context_secret":"` + other + `",` + assertion, 200, continuation},
		{"POST", "/auth/passkeys/verify", "session", `{"purpose":"step_up",` + assertion, 200, `{"purpose":"step_up","expires_at":"` + instant + `"}`},
		{"GET", "/me/passkeys", "session", "", 200, `{"items":[` + key + `]}`},
		{"DELETE", "/me/passkeys/" + id, "session", "", 204, ""},
		{"POST", "/auth/recovery-requests", "", `{"email":"demo@campus.example.test"}`, 202, ""},
		{"POST", "/admin/users/" + id + "/suspensions", "session", `{"reason_code":"compromise","expected_security_version":1}`, 204, ""},
	} {
		t.Run(tc.method+" "+tc.path+"/"+http.StatusText(tc.status), func(t *testing.T) {
			req := request(tc.method, tc.path, tc.body, tc.auth)
			if ok, issues := contract(tc.path).ValidateHttpRequest(req); !ok {
				t.Fatalf("requête IAM hors contrat: %v", issues)
			}
			checkResponse(t, req, tc.status, tc.reply, true)
		})
	}

	for _, tc := range []struct{ name, method, path, auth, body string }{
		{"courriel mal formé", "POST", "/auth/email/challenges", "", strings.Replace(start, "demo@", "", 1)},
		{"redirection libre", "POST", "/auth/email/challenges", "", strings.TrimSuffix(start, "}") + `,"redirect":"https://example.invalid"}`},
		{"sans preuve", "POST", "/auth/email/verify", "", proof + "}"},
		{"deux preuves", "POST", "/auth/email/verify", "", proof + link + `,"confirmed":true,"otp":"123456"}`},
		{"sans confirmation", "POST", "/auth/email/verify", "", proof + link + "}"},
		{"confirmation refusée", "POST", "/auth/email/verify", "", proof + link + `,"confirmed":false}`},
		{"OTP entier", "POST", "/auth/email/verify", "", proof + `,"otp":123456}`},
		{"OTP trop court", "POST", "/auth/email/verify", "", proof + `,"otp":"12345"}`},
		{"sans contexte", "POST", "/auth/email/verify", "", `{"challenge_id":"` + id + `","otp":"123456"}`},
		{"finalisation sans contexte", "POST", "/auth/sessions", "session", ""},
		{"accès pour renouvellement", "POST", "/auth/sessions/refresh", "", `{"access_token":"` + token + `"}`},
		{"renouvellement sans jeton", "POST", "/auth/sessions/refresh", "", `{}`},
		{"renouvellement avec rôle", "POST", "/auth/sessions/refresh", "", `{"refresh_token":"` + other + `","role":"admin"}`},
		{"retrait anonyme", "DELETE", "/me/passkeys/" + id, "", ""},
		{"action non prévue", "POST", "/auth/passkeys/options", "session", `{"purpose":"step_up","action":"grant_admin","target_id":"` + id + `"}`},
		{"assertion sans signature", "POST", "/auth/passkeys/verify", "session", `{"purpose":"step_up",` + strings.Replace(assertion, `"signature":"ZA",`, "", 1)},
		{"récupération avec rôle", "POST", "/auth/recovery-requests", "", `{"email":"demo@campus.example.test","role":"admin"}`},
		{"suspension sans version", "POST", "/admin/users/" + id + "/suspensions", "session", `{"reason_code":"compromise"}`},
		{"suspension anonyme", "POST", "/admin/users/" + id + "/suspensions", "", `{"reason_code":"compromise","expected_security_version":1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if ok, _ := contract(tc.path).ValidateHttpRequest(request(tc.method, tc.path, tc.body, tc.auth)); ok {
				t.Fatal("requête interdite acceptée par le contrat")
			}
		})
	}

	for _, tc := range []struct {
		name, method, path string
		status             int
		body               string
	}{
		{"existence du compte", "POST", "/auth/email/challenges", 202, strings.TrimSuffix(accepted, "}") + `,"exists":true}`},
		{"secret dans la liste", "GET", "/me/sessions", 200, `{"items":[],"access_token":"` + token + `"}`},
		{"UV facultative", "POST", "/auth/passkeys/options", 200, strings.Replace(auth, "required", "preferred", 1)},
		{"clé privée", "GET", "/me/passkeys", 200, `{"items":[` + strings.TrimSuffix(key, "}") + `,"privateKey":"ZA"}]}`},
		{"détail interne", "POST", "/auth/email/challenges", 429, `{"code":"rate_limited","request_id":"` + requestID + `","debug":"trace"}`},
		{"code incohérent", "POST", "/auth/email/challenges", 429, `{"code":"conflict","request_id":"` + requestID + `"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := request(tc.method, tc.path, "", "")
			checkResponse(t, req, tc.status, tc.body, false)
		})
	}
}

// Lors du passage à une route réelle, déplacer ensemble son contrat et ses tests.
func TestContractIAMNotPublished(t *testing.T) {
	data, err := os.ReadFile("../../api/iam.draft.json")
	if err != nil {
		t.Fatal(err)
	}
	var draft struct {
		Paths map[string]map[string]json.RawMessage
	}
	if err := json.Unmarshal(data, &draft); err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{"dev", "production"} {
		mux := httpapi.NewMux(stubPinger{}, env, nil)
		for path, methods := range draft.Paths {
			if strings.Contains(api.OpenAPI, `"`+path+`"`) {
				t.Errorf("opération de conception déjà publiée dans Swagger: %s", path)
			}
			url := strings.ReplaceAll(path, "{id}", "b63ef490-157d-4c0d-b97b-0f83283a44c9")
			for method := range methods {
				rec := httptest.NewRecorder()
				req := httptest.NewRequestWithContext(t.Context(), strings.ToUpper(method), url, nil)
				mux.ServeHTTP(rec, req)
				if rec.Code != http.StatusNotFound {
					t.Errorf("%s %s %s: %d, attendu 404", env, method, path, rec.Code)
				}
			}
		}
	}
}
