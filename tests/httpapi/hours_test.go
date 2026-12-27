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

func TestContractHours(t *testing.T) {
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
		{"GET", "/clubs/" + id + "/missions", ""},
		{"POST", "/clubs/" + id + "/missions", `{"assignee_id":"` + id + `","title":"Stand","reference_minutes":120}`},
		{"GET", "/me/missions", ""},
		{"POST", "/missions/" + id + "/declarations", `{"minutes":90,"comment":"Stand du forum"}`},
		{"PATCH", "/me/hour-declarations/" + id, `{"minutes":60}`},
		{"POST", "/me/hour-declarations/" + id + "/cancellation", ""},
		{"GET", "/me/hours", ""},
		{"GET", "/clubs/" + id + "/hour-declarations", ""},
		{"GET", "/clubs/" + id + "/hour-declarations?status=returned", ""},
		{"POST", "/hour-declarations/" + id + "/prevalidation", `{"decision":"prevalidate"}`},
		{"POST", "/hour-declarations/" + id + "/prevalidation", `{"decision":"return","note":"Préciser"}`},
		{"GET", "/school/hour-declarations", ""},
		{"GET", "/school/hour-declarations?status=approved", ""},
		{"POST", "/hour-declarations/" + id + "/approval", `{"decision":"approve"}`},
		{"POST", "/hour-declarations/" + id + "/adjustments", `{"minutes":-30,"reason":"Erreur de saisie"}`},
		{"GET", "/clubs/" + id + "/hour-validators", ""},
		{"PUT", "/clubs/" + id + "/hour-validators/" + id, ""},
		{"DELETE", "/clubs/" + id + "/hour-validators/" + id, ""},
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
	for _, tc := range []struct{ path, body string }{
		{"/hour-declarations/" + id + "/approval", `{"decision":"prevalidate"}`},
		{"/hour-declarations/" + id + "/prevalidation", `{"decision":"approve"}`},
		{"/hour-declarations/" + id + "/adjustments", `{"minutes":0,"reason":"x"}`},
		{"/hour-declarations/" + id + "/adjustments", `{"minutes":10}`},
		{"/missions/" + id + "/declarations", `{"minutes":0}`},
		{"/missions/" + id + "/declarations", `{"minutes":1441}`},
		{"/missions/" + id + "/declarations", `{"minutes":1.5}`},
		{"/missions/" + id + "/declarations", `{"minutes":60,"user_id":"` + id + `"}`},
		{"/clubs/" + id + "/missions", `{"assignee_id":"` + id + `","title":"x","reference_minutes":6001}`},
		{"/clubs/" + id + "/missions", `{"title":"x","reference_minutes":60}`},
	} {
		req := httptest.NewRequestWithContext(t.Context(), "POST", "/v1"+tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", bearer)
		if ok, _ := v.ValidateHttpRequest(req); ok {
			t.Errorf("corps interdit accepté par OpenAPI: %s %s", tc.path, tc.body)
		}
	}
}

// TestHoursInput vérifie que le transport refuse les entrées invalides avant
// toute transaction : un 503 signifie que la base a été sollicitée.
func TestHoursInput(t *testing.T) {
	mux := httpapi.NewMux(stubPinger{}, "production", nil)
	auth := "Bearer " + strings.Repeat("A", 43)
	const id = "b63ef490-157d-4c0d-b97b-0f83283a44c9"
	check := func(method, path, body string, status int) {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), method, "/v1"+path, strings.NewReader(body))
		req.Header.Set("Authorization", auth)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var failure struct {
			Code string
			ID   string `json:"request_id"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &failure); err != nil {
			t.Fatal(err)
		}
		want := map[int]string{400: "invalid_request", 503: "unavailable"}[status]
		if rec.Code != status || failure.ID != rec.Header().Get("X-Request-ID") || failure.Code != want {
			t.Errorf("%s %s %s: %d %v, attendu %d", method, path, body, rec.Code, failure, status)
		}
	}
	mission := func(fields string) string { return `{"assignee_id":"` + id + `",` + fields + `}` }
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"POST", "/clubs/" + id + "/missions", mission(`"title":"Stand","reference_minutes":120`), 503},
		{"POST", "/clubs/" + id + "/missions", mission(`"title":"   ","reference_minutes":120`), 400},
		{"POST", "/clubs/" + id + "/missions", mission(`"title":"a\u0007b","reference_minutes":120`), 400},
		{"POST", "/clubs/" + id + "/missions", mission(`"title":"` + strings.Repeat("é", 121) + `","reference_minutes":1`), 400},
		{"POST", "/clubs/" + id + "/missions", mission(`"title":"Stand","reference_minutes":0`), 400},
		{"POST", "/clubs/" + id + "/missions", mission(`"title":"Stand","reference_minutes":6001`), 400},
		{"POST", "/clubs/" + id + "/missions", mission(`"title":"Stand","reference_minutes":60,"club_id":"x"`), 400},
		{"POST", "/clubs/" + id + "/missions", `{"assignee_id":"forgé","title":"Stand","reference_minutes":60}`, 400},
		{"POST", "/clubs/no/missions", mission(`"title":"Stand","reference_minutes":60`), 400},
		{"POST", "/missions/" + id + "/declarations", `{"minutes":1440}`, 503},
		{"POST", "/missions/" + id + "/declarations", `{"minutes":-5}`, 400},
		{"POST", "/missions/" + id + "/declarations", `{"minutes":1441}`, 400},
		{"POST", "/missions/" + id + "/declarations", `{"minutes":"60"}`, 400},
		{"POST", "/missions/" + id + "/declarations", `{"minutes":1e2}`, 400},
		{"POST", "/missions/" + id + "/declarations", `{"minutes":60,"comment":"` + strings.Repeat("x", 501) + `"}`, 400},
		{"PATCH", "/me/hour-declarations/" + id, `{"minutes":0}`, 400},
		{"POST", "/me/hour-declarations/" + id + "/cancellation", `{}`, 400},
		{"POST", "/hour-declarations/" + id + "/prevalidation", `{"decision":"return"}`, 503},
		{"POST", "/hour-declarations/" + id + "/approval", `{"decision":"approve","note":"` + strings.Repeat("x", 501) + `"}`, 400},
		{"POST", "/hour-declarations/" + id + "/adjustments", `{"minutes":0,"reason":"Erreur"}`, 400},
		{"POST", "/hour-declarations/" + id + "/adjustments", `{"minutes":1441,"reason":"Erreur"}`, 400},
		{"POST", "/hour-declarations/" + id + "/adjustments", `{"minutes":-30,"reason":"  "}`, 400},
		{"POST", "/hour-declarations/" + id + "/adjustments", `{"minutes":-30,"reason":"Erreur"}`, 503},
		{"GET", "/clubs/" + id + "/hour-declarations?status=approved", "", 503},
		{"GET", "/clubs/" + id + "/hour-declarations?status=a&status=b", "", 400},
		{"GET", "/clubs/" + id + "/hour-declarations?club=x", "", 400},
		{"GET", "/clubs/" + id + "/hour-declarations", "{}", 400},
		{"GET", "/me/hours?user_id=" + id, "", 400},
		{"PUT", "/clubs/" + id + "/hour-validators/no", "", 400},
		{"DELETE", "/clubs/" + id + "/hour-validators/" + id, `{}`, 400},
	} {
		check(tc.method, tc.path, tc.body, tc.status)
	}
}
