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

func TestContractClubs(t *testing.T) {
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
	bearer := "Bearer " + strings.Repeat("A", 43)
	for _, tc := range []struct {
		method, path, body string
	}{
		{"GET", "/clubs", ""},
		{"GET", "/clubs/" + id, ""},
		{"GET", "/clubs/" + id + "/requests", ""},
		{"POST", "/clubs/" + id + "/requests", `{"message":"Disponible le mardi"}`},
		{"POST", "/clubs/" + id + "/requests", `{"message":""}`},
		{"GET", "/me/club-requests", ""},
		{"PATCH", "/me/club-requests/" + id, `{"message":"Précision"}`},
		{"POST", "/me/club-requests/" + id + "/withdrawal", ""},
		{"POST", "/club-requests/" + id + "/decision", `{"decision":"accept"}`},
		{"POST", "/club-requests/" + id + "/decision", `{"decision":"refuse","note":"Motif"}`},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			for _, auth := range []string{"", bearer} {
				req := httptest.NewRequestWithContext(t.Context(), tc.method, "/v1"+tc.path, strings.NewReader(tc.body))
				if tc.body != "" {
					req.Header.Set("Content-Type", "application/json")
				}
				want := 401
				if auth != "" {
					req.Header.Set("Authorization", auth)
					want = 503
				}
				rec := httptest.NewRecorder()
				httpapi.NewMux(stubPinger{}, "production", nil).ServeHTTP(rec, req)
				resp := rec.Result()
				defer func() {
					if err := resp.Body.Close(); err != nil {
						t.Error(err)
					}
				}()
				if resp.StatusCode != want {
					t.Fatalf("statut %d, attendu %d", resp.StatusCode, want)
				}
				if ok, issues := v.ValidateHttpResponse(req, resp); !ok {
					t.Fatalf("réponse hors contrat: %v", issues)
				}
				if tc.body != "" {
					req.Body = io.NopCloser(strings.NewReader(tc.body))
				}
				if ok, issues := v.ValidateHttpRequest(req); ok != (auth != "") {
					t.Fatalf("contrat de la requête, authentifiée=%t, erreurs=%v", auth != "", issues)
				}
			}
		})
	}
	for _, body := range []string{
		`{"role":"admin"}`, `{"decision":"delete"}`, `{"decision":"accept","note":null}`,
		`{"message":null}`, `{"message":true}`, `{"club_id":"forgé"}`, `{}`, `{"message":"x"}{}`,
	} {
		req := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/club-requests/"+id+"/decision", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", bearer)
		if ok, _ := v.ValidateHttpRequest(req); ok {
			t.Errorf("corps interdit accepté par OpenAPI: %s", body)
		}
	}
}

func TestClubInput(t *testing.T) {
	mux := httpapi.NewMux(stubPinger{}, "production", nil)
	auth := "Bearer " + strings.Repeat("A", 43)
	const id = "b63ef490-157d-4c0d-b97b-0f83283a44c9"
	check := func(method, path, media, body string, status int, headers ...string) {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), method, "/v1"+path, strings.NewReader(body))
		for _, h := range headers {
			req.Header.Add("Authorization", h)
		}
		req.Header.Set("Content-Type", media)
		req.Header.Set("X-User-ID", "admin")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var failure struct {
			Code string
			ID   string `json:"request_id"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &failure); err != nil {
			t.Fatal(err)
		}
		want := map[int]string{400: "invalid_request", 401: "invalid_proof", 404: "not_found", 503: "unavailable"}[status]
		if rec.Code != status || failure.ID == "" || failure.ID != rec.Header().Get("X-Request-ID") || failure.Code != want {
			t.Errorf("%s %s: %d %v, attendu %d %s", method, path, rec.Code, failure, status, want)
		}
	}
	check("GET", "/clubs", "", "", 401, auth, auth)
	check("GET", "/clubs", "", "{}", 400, auth)
	check("GET", "/clubs/"+id, "", "", 503, auth)
	check("GET", "/clubs/no", "", "", 400, auth)
	check("GET", "/clubs/"+id+"/requests", "", "", 503, auth)
	check("GET", "/me/club-requests", "", "", 503, auth)
	check("POST", "/clubs/"+id+"/requests", "application/json", `{"message":"ok","role":"admin"}`, 400, auth)
	check("POST", "/clubs/"+id+"/requests", "text/plain", `{"message":"ok"}`, 400, auth)
	check("POST", "/clubs/"+id+"/requests", "application/json", `{"message":"`+strings.Repeat("é", 501)+`"}`, 400, auth)
	check("PATCH", "/me/club-requests/"+id, "application/json", `{"message":""}`, 400, auth)
	check("PATCH", "/me/club-requests/no", "application/json", `{"message":"ok"}`, 400, auth)
	check("POST", "/me/club-requests/"+id+"/withdrawal", "application/json", `{}`, 400, auth)
	check("POST", "/club-requests/"+id+"/decision", "application/json", `{"decision":"accept","note":"x"}`, 503, auth)
	check("POST", "/club-requests/"+id+"/decision", "application/json", `{"decision":"accept","note":"x","role":"admin"}`, 400, auth)
	check("POST", "/club-requests/no/decision", "application/json", `{"decision":"accept"}`, 400, auth)
	for _, h := range []string{"Basic token", "Bearer missing", auth + "=", auth[:len(auth)-1] + "B"} {
		check("GET", "/clubs", "", "", 401, h)
	}
}
