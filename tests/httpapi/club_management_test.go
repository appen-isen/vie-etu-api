package httpapi_test

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pb33f/libopenapi"
	validator "github.com/pb33f/libopenapi-validator"
	"github.com/pb33f/libopenapi-validator/config"

	"appen/vie-etu-api/api"
	"appen/vie-etu-api/internal/httpapi"
)

// TestClubManagementRoutes vérifie le contrat de la gestion d'un club et les
// refus d'entrée avant toute transaction (503 = base sollicitée).
func TestClubManagementRoutes(t *testing.T) {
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
	future := time.Now().Add(180 * 24 * time.Hour).UTC().Format(time.RFC3339)
	farFuture := time.Now().Add(3 * 366 * 24 * time.Hour).UTC().Format(time.RFC3339)
	mux := httpapi.NewMux(stubPinger{}, "production", nil)
	for _, tc := range []struct {
		method, path, body string
		status             int
		valid              bool
	}{
		{"PATCH", "/v1/clubs/" + id, `{"description":"Nouvelle présentation","logo":"🦉"}`, 503, true},
		{"PATCH", "/v1/clubs/" + id, `{"logo":"https://pistage.example"}`, 400, false},
		{"PATCH", "/v1/clubs/" + id, `{"name":"Renommé"}`, 400, false},
		{"PATCH", "/v1/clubs/" + id, `{"activity":"` + strings.Repeat("x", 201) + `"}`, 400, false},
		{"GET", "/v1/clubs/" + id + "/members", "", 503, true},
		{"PUT", "/v1/clubs/" + id + "/members/" + id, `{"role":"activity_manager"}`, 503, true},
		{"PUT", "/v1/clubs/" + id + "/members/" + id, `{"role":"treasurer","mandate_ends_at":"` + future + `"}`, 503, true},
		{"PUT", "/v1/clubs/" + id + "/members/" + id, `{"role":"secretary","mandate_ends_at":"2020-01-01T00:00:00Z"}`, 400, true},
		{"PUT", "/v1/clubs/" + id + "/members/" + id, `{"role":"member","mandate_ends_at":"` + future + `"}`, 400, true},
		{"PUT", "/v1/clubs/" + id + "/members/" + id, `{"role":"secretary","mandate_ends_at":"` + farFuture + `"}`, 400, true},
		{"PUT", "/v1/clubs/" + id + "/members/" + id, `{"role":"president"}`, 400, false},
		{"PUT", "/v1/clubs/" + id + "/members/" + id, `{"role":"manager"}`, 400, false},
		{"PUT", "/v1/clubs/x/members/" + id, `{"role":"secretary"}`, 400, false},
		{"DELETE", "/v1/clubs/" + id + "/members/" + id, "", 503, true},
		{"DELETE", "/v1/me/clubs/" + id, "", 503, true},
		{"DELETE", "/v1/me/clubs/x", "", 400, false},
		{"POST", "/v1/clubs/" + id + "/presidency", `{"successor_id":"` + id + `"}`, 503, true},
		{"POST", "/v1/clubs/" + id + "/presidency", `{"successor_id":"moi"}`, 400, false},
		{"POST", "/v1/admin/clubs/" + id + "/reactivation", `{"reason":"Bureau renouvelé"}`, 503, true},
		{"POST", "/v1/admin/clubs/" + id + "/reactivation", `{"reason":""}`, 400, false},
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
