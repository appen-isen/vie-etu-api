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

func TestContractProfiles(t *testing.T) {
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
		{"GET", "/me", ""},
		{"PATCH", "/me", `{"pseudonym":"demo"}`},
		{"GET", "/campuses", ""},
		{"GET", "/students", ""},
		{"GET", "/students/" + id, ""},
		{"DELETE", "/me", `{"confirm":true}`},
		{"POST", "/me/deactivation", `{"confirm":true}`},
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
	for _, body := range []string{`{"role":"admin"}`, `{"campus_id":"` + id + `"}`, `{}`, `{"visible":null}`, `{"first_name":"É "}`, `{"last_name":" "}`, `{"bio":"\u0000"}`, `{"pseudonym":"bad name"}`} {
		req := httptest.NewRequestWithContext(t.Context(), "PATCH", "/v1/me", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", bearer)
		if ok, _ := v.ValidateHttpRequest(req); ok {
			t.Errorf("corps interdit accepté par OpenAPI: %s", body)
		}
	}
}

func TestProfileInput(t *testing.T) {
	mux := httpapi.NewMux(stubPinger{}, "production", nil)
	auth := "Bearer " + strings.Repeat("A", 43)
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
		if rec.Code != status || failure.ID == "" || failure.ID != rec.Header().Get("X-Request-ID") ||
			failure.Code != map[int]string{400: "invalid_request", 401: "invalid_proof", 503: "unavailable"}[status] {
			t.Errorf("%s %s: %d %v, attendu %d", method, path, rec.Code, failure, status)
		}
	}
	check("GET", "/me", "", "", 401, auth, auth)
	for _, h := range []string{"Basic token", "Bearer missing", auth + "=", auth[:len(auth)-1] + "B"} {
		check("GET", "/me", "", "", 401, h)
	}
	for _, body := range []string{
		`{}`, `null`, `{"role":"admin"}`, `{"user_id":"forgé"}`, `{"email":"secret"}`, `{"status":"approved"}`,
		`{"visible":false,"visible":true}`, `{"Visible":false}`, `{"bio":null}`, `{"bio":true}`, `{"bio":"\u0000"}`,
		`{"pseudonym":"non valide"}`, `{"last_name":" "}`, `{"first_name":"É\n"}`, `{"avatar":"https://example.invalid/a"}`,
		`{"campus_id":"a"}`, `{"promotion_id":"a"}`, `{"campus_id":"a","promotion_id":"b"}`,
		`{"bio":"` + strings.Repeat("é", 501) + `"}`, `{"bio":""}{}`, `{"bio":"x"}` + strings.Repeat(" ", 8192), string([]byte{0xff}),
	} {
		check("PATCH", "/me", "application/json", body, 400, auth)
	}
	check("PATCH", "/me", "text/plain", `{"bio":""}`, 400, auth)
	check("POST", "/me/deactivation", "application/json", `{"confirm":false}`, 400, auth)
	check("DELETE", "/me", "application/json", `{"confirm":true,"id":"x"}`, 400, auth)
	check("GET", "/me", "application/json", `{}`, 400, auth)
	for _, path := range []string{"/me?id=1", "/students/no", "/students?limit=-1", "/students?limit=101",
		"/students?limit=0", "/students?limit=a", "/students?limit=1&limit=2", "/students?cursor=unknown",
		"/students?q=", "/students?q=%25", "/students?q=%zz", "/students?campus_id=a"} {
		check("GET", path, "", "", 400, auth)
	}
	check("PATCH", "/me", "application/json; charset=utf-8", `{"bio":"`+strings.Repeat("é", 500)+`","visible":false}`, 503, auth)
}
