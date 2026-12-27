package httpapi_test

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pb33f/libopenapi"
	validator "github.com/pb33f/libopenapi-validator"
	"github.com/pb33f/libopenapi-validator/config"

	"appen/vie-etu-api/api"
	appconfig "appen/vie-etu-api/internal/config"
	"appen/vie-etu-api/internal/httpapi"
)

// TestSessionRoutes vérifie que les routes n'existent qu'avec l'IAM configurée,
// les refus avant toute transaction et la conformité des réponses.
func TestSessionRoutes(t *testing.T) {
	doc, err := libopenapi.NewDocument([]byte(api.OpenAPI))
	if err != nil {
		t.Fatal(err)
	}
	v, errs := validator.NewValidator(doc, config.WithFormatAssertions(), config.WithRejectUndeclaredRequestBody())
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	t.Cleanup(v.Release)
	const id = "b63ef490-157d-4c0d-b97b-0f83283a44c9"
	secret := strings.Repeat("A", 43)
	refresh := `{"refresh_token":"` + secret + `"}`
	for _, tc := range []struct {
		name, method, path, body, auth, context string
		iam                                     bool
		status                                  int
	}{
		{"sans IAM", "POST", "/v1/auth/sessions/refresh", refresh, "", "", false, 404},
		{"sans IAM", "GET", "/v1/me/sessions", "", secret, "", false, 404},
		{"finalisation", "POST", "/v1/auth/sessions", "", secret, secret, true, 503},
		{"finalisation sans contexte", "POST", "/v1/auth/sessions", "", secret, "", true, 401},
		{"finalisation sans continuation", "POST", "/v1/auth/sessions", "", "", secret, true, 401},
		{"finalisation avec corps", "POST", "/v1/auth/sessions", `{}`, secret, secret, true, 400},
		{"renouvellement", "POST", "/v1/auth/sessions/refresh", refresh, "", "", true, 503},
		{"renouvellement avec accès", "POST", "/v1/auth/sessions/refresh", refresh, secret, "", true, 400},
		{"renouvellement mal formé", "POST", "/v1/auth/sessions/refresh", `{"refresh_token":"court"}`, "", "", true, 401},
		{"renouvellement avec rôle", "POST", "/v1/auth/sessions/refresh", `{"refresh_token":"` + secret + `","role":"admin"}`, "", "", true, 400},
		{"liste", "GET", "/v1/me/sessions", "", secret, "", true, 503},
		{"liste anonyme", "GET", "/v1/me/sessions", "", "", "", true, 401},
		{"liste avec filtre", "GET", "/v1/me/sessions?limit=5", "", secret, "", true, 400},
		{"fermeture", "DELETE", "/v1/me/sessions/" + id, "", secret, "", true, 503},
		{"fermeture invalide", "DELETE", "/v1/me/sessions/x", "", secret, "", true, 400},
		{"fermeture globale", "DELETE", "/v1/me/sessions", "", secret, "", true, 503},
		{"continuation refusée", "DELETE", "/v1/me/sessions", "", secret, secret, true, 401},
		{"rôles", "GET", "/v1/me/roles", "", secret, "", false, 503},
		{"rôles anonymes", "GET", "/v1/me/roles", "", "", "", false, 401},
	} {
		t.Run(tc.name+" "+tc.method+" "+tc.path, func(t *testing.T) {
			var email *appconfig.Email
			if tc.iam {
				email = &appconfig.Email{}
			}
			req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, strings.NewReader(tc.body))
			if tc.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			if tc.auth != "" {
				req.Header.Set("Authorization", "Bearer "+tc.auth)
			}
			if tc.context != "" {
				req.Header.Set("X-Studysen-Context", tc.context)
			}
			rec := httptest.NewRecorder()
			httpapi.NewMux(stubPinger{}, "production", email).ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("statut %d, attendu %d", rec.Code, tc.status)
			}
			if tc.status == 404 {
				return
			}
			if tc.body != "" {
				req.Body = io.NopCloser(strings.NewReader(tc.body))
			}
			resp := rec.Result()
			defer func() {
				if err := resp.Body.Close(); err != nil {
					t.Error(err)
				}
			}()
			if ok, issues := v.ValidateHttpResponse(req, resp); !ok {
				t.Fatalf("réponse hors contrat: %v", issues)
			}
		})
	}
}
