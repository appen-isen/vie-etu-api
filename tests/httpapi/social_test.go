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

// TestSocialRoutes vérifie le contrat du réseau social et les refus
// d'entrée avant toute transaction (503 = base sollicitée).
func TestSocialRoutes(t *testing.T) {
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
	until := time.Now().Add(30 * 24 * time.Hour).UTC().Format(time.RFC3339)
	mux := httpapi.NewMux(stubPinger{}, "production", nil)
	for _, tc := range []struct {
		method, path, body string
		status             int
		valid              bool
	}{
		{"GET", "/v1/feed", "", 503, true},
		{"GET", "/v1/feed?limit=10&before=" + id + "&club_id=" + id, "", 503, true},
		{"GET", "/v1/feed?limit=deux", "", 400, false},
		{"GET", "/v1/feed?campus_id=" + id, "", 400, true},
		{"GET", "/v1/feed?limit=1&limit=2", "", 400, true},
		{"POST", "/v1/posts", `{"body":"Bonjour le campus"}`, 503, true},
		{"POST", "/v1/posts", `{"body":"Ma promo","audience":"promotion"}`, 503, true},
		{"POST", "/v1/posts", `{"body":"Club","author":"club","club_id":"` + id + `","audience":"all"}`, 503, true},
		{"POST", "/v1/posts", `{"body":"Club","author":"club","club_id":"` + id + `","audience":"campuses","campus_ids":["` + id + `"]}`, 503, true},
		{"POST", "/v1/posts", `{"body":"Annonce","author":"promotion","promotion_id":"` + id + `","audience":"promotion"}`, 503, true},
		{"POST", "/v1/posts", `{"body":"Tous","audience":"all"}`, 400, true},
		{"POST", "/v1/posts", `{"body":"Club","author":"club","audience":"campus"}`, 400, true},
		{"POST", "/v1/posts", `{"body":"Liste","author":"club","club_id":"` + id + `","audience":"campuses"}`, 400, true},
		{"POST", "/v1/posts", `{"body":"Doublon","author":"club","club_id":"` + id + `","audience":"campuses","campus_ids":["` + id + `","` + id + `"]}`, 400, false},
		{"POST", "/v1/posts", `{"body":"   "}`, 400, true},
		{"POST", "/v1/posts", `{"body":"` + strings.Repeat("x", 2001) + `"}`, 400, false},
		{"POST", "/v1/posts", `{"body":"Forgé","author_id":"` + id + `"}`, 400, false},
		{"GET", "/v1/posts/" + id, "", 503, true},
		{"GET", "/v1/posts/x", "", 400, false},
		{"PATCH", "/v1/posts/" + id, `{"body":"Corrigé"}`, 503, true},
		{"PATCH", "/v1/posts/" + id, `{"body":"Corrigé","audience":"all"}`, 400, false},
		{"DELETE", "/v1/posts/" + id, "", 503, true},
		{"GET", "/v1/posts/" + id + "/comments", "", 503, true},
		{"POST", "/v1/posts/" + id + "/comments", `{"body":"Bravo"}`, 503, true},
		{"POST", "/v1/posts/" + id + "/comments", `{"body":"` + strings.Repeat("x", 1001) + `"}`, 400, false},
		{"DELETE", "/v1/comments/" + id, "", 503, true},
		{"PUT", "/v1/posts/" + id + "/reaction", `{"emoji":"🎉"}`, 503, true},
		{"PUT", "/v1/posts/" + id + "/reaction", `{"emoji":"💩"}`, 400, false},
		{"DELETE", "/v1/posts/" + id + "/reaction", "", 503, true},
		{"POST", "/v1/reports", `{"post_id":"` + id + `","reason":"Propos injurieux"}`, 503, true},
		{"POST", "/v1/reports", `{"comment_id":"` + id + `","reason":"Spam"}`, 503, true},
		{"POST", "/v1/reports", `{"post_id":"` + id + `","comment_id":"` + id + `","reason":"Deux"}`, 400, true},
		{"POST", "/v1/reports", `{"reason":"Sans cible"}`, 400, true},
		{"GET", "/v1/moderation/reports", "", 503, true},
		{"GET", "/v1/moderation/reports?status=actioned", "", 503, true},
		{"POST", "/v1/moderation/reports/" + id + "/decision", `{"decision":"hide","note":"Insulte"}`, 503, true},
		{"POST", "/v1/moderation/reports/" + id + "/decision", `{"decision":"hide"}`, 400, true},
		{"POST", "/v1/moderation/reports/" + id + "/decision", `{"decision":"delete"}`, 400, false},
		{"GET", "/v1/admin/roles", "", 503, true},
		{"POST", "/v1/admin/roles", `{"user_id":"` + id + `","role":"campus_moderator","campus_id":"` + id + `"}`, 503, true},
		{"POST", "/v1/admin/roles", `{"user_id":"` + id + `","role":"class_delegate","promotion_id":"` + id + `","ends_at":"` + until + `"}`, 503, true},
		{"POST", "/v1/admin/roles", `{"user_id":"` + id + `","role":"class_delegate","campus_id":"` + id + `"}`, 400, true},
		{"POST", "/v1/admin/roles", `{"user_id":"` + id + `","role":"campus_moderator","campus_id":"` + id + `","ends_at":"2020-01-01T00:00:00Z"}`, 400, true},
		{"POST", "/v1/admin/roles", `{"user_id":"` + id + `","role":"super_admin","campus_id":"` + id + `"}`, 400, false},
		{"DELETE", "/v1/admin/roles/" + id, "", 503, true},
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
