package httpapi_test

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pb33f/libopenapi"
	validator "github.com/pb33f/libopenapi-validator"
	"github.com/pb33f/libopenapi-validator/config"

	"appen/vie-etu-api/api"
	"appen/vie-etu-api/internal/httpapi"
)

// TestPlatformRoutes vérifie le contrat des routes d'administration globale
// et les refus d'entrée avant toute transaction (503 = base sollicitée).
func TestPlatformRoutes(t *testing.T) {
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
	mux := httpapi.NewMux(stubPinger{}, "production", nil)
	for _, tc := range []struct {
		method, path, body string
		status             int
		valid              bool
	}{
		{"POST", "/v1/club-integrations", `{"name":"Club robotique","description":"Robots","activity":"Tech"}`, 503, true},
		{"POST", "/v1/club-integrations", `{"name":"BDE Nantes","kind":"bde"}`, 503, true},
		{"POST", "/v1/club-integrations", `{"name":"Asso","kind":"association"}`, 400, false},
		{"POST", "/v1/club-integrations", `{"name":"   "}`, 400, true},
		{"POST", "/v1/club-integrations", `{"name":"a\u0007b"}`, 400, false},
		{"POST", "/v1/club-integrations", `{"name":"Club","campus_id":"` + id + `"}`, 400, false},
		{"POST", "/v1/club-integrations", `{"name":"` + strings.Repeat("é", 101) + `"}`, 400, false},
		{"GET", "/v1/me/club-integrations", "", 503, true},
		{"POST", "/v1/me/club-integrations/" + id + "/withdrawal", "", 503, true},
		{"POST", "/v1/me/club-integrations/x/withdrawal", "", 400, false},
		{"GET", "/v1/admin/club-integrations", "", 503, true},
		{"GET", "/v1/admin/club-integrations?status=refused", "", 503, true},
		{"GET", "/v1/admin/club-integrations?status=a&status=b", "", 400, false},
		{"GET", "/v1/admin/club-integrations?club=x", "", 400, true},
		{"POST", "/v1/admin/club-integrations/" + id + "/decision", `{"decision":"accept"}`, 503, true},
		{"POST", "/v1/admin/club-integrations/" + id + "/decision", `{"decision":"accept","note":"` + strings.Repeat("x", 501) + `"}`, 400, false},
		{"POST", "/v1/admin/club-integrations/" + id + "/decision", `{"decision":"accept","role":"admin"}`, 400, false},
		{"POST", "/v1/admin/clubs/" + id + "/deactivation", `{"reason":"Inactif depuis deux ans"}`, 503, true},
		{"POST", "/v1/admin/clubs/" + id + "/deactivation", `{}`, 400, false},
		{"POST", "/v1/admin/transfer", `{"successor_id":"` + id + `"}`, 503, true},
		{"POST", "/v1/admin/campuses", `{"name":"Campus de Brest"}`, 503, true},
		{"POST", "/v1/admin/campuses", `{"name":" "}`, 400, true},
		{"POST", "/v1/admin/campuses", `{"name":"Brest","id":"` + id + `"}`, 400, false},
		{"POST", "/v1/admin/campuses/" + id + "/promotions", `{"name":"CIR 2028"}`, 503, true},
		{"POST", "/v1/admin/campuses/x/promotions", `{"name":"CIR 2028"}`, 400, false},
		{"POST", "/v1/admin/transfer", `{"successor_id":"moi"}`, 400, false},
	} {
		t.Run(tc.method+" "+tc.path+" "+tc.body, func(t *testing.T) {
			for _, auth := range []bool{false, true} {
				req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, strings.NewReader(tc.body))
				if tc.body != "" {
					req.Header.Set("Content-Type", "application/json")
				}
				want := 401
				if auth {
					req.Header.Set("Authorization", "Bearer "+strings.Repeat("A", 43))
					want = tc.status
				}
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				if rec.Code != want {
					t.Fatalf("authentifiée=%t: statut %d, attendu %d", auth, rec.Code, want)
				}
				var failure struct {
					Code string
					ID   string `json:"request_id"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &failure); err != nil || failure.ID != rec.Header().Get("X-Request-ID") {
					t.Fatalf("erreur non uniforme %s", rec.Body.String())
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
				if auth {
					req.Body = io.NopCloser(strings.NewReader(tc.body))
					if ok, _ := v.ValidateHttpRequest(req); ok != tc.valid {
						t.Fatalf("validité de la requête %t, attendu %t", ok, tc.valid)
					}
				}
			}
		})
	}
}
