package httpapi_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"appen/vie-etu-api/internal/config"
	"appen/vie-etu-api/internal/httpapi"
)

// Les routes de preuve existent dès que l'IAM est configurée, y compris en
// production avec un relais SMTP ; sans configuration, elles sont absentes.
func TestEmailOnlyWhenConfigured(t *testing.T) {
	for _, tc := range []struct {
		env  string
		cfg  *config.Email
		want int
	}{
		{"dev", nil, 404}, {"production", nil, 404}, {"production", &config.Email{}, 400}, {"dev", &config.Email{}, 400},
	} {
		mux := httpapi.NewMux(stubPinger{}, tc.env, tc.cfg)
		for _, route := range []string{"email/challenges", "email/verify", "sessions/refresh"} {
			w := httptest.NewRecorder()
			r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/auth/"+route, strings.NewReader(`{"role":"admin"}`))
			r.Header.Set("Content-Type", "application/json")
			mux.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Errorf("%s %s: %d attendu %d", tc.env, route, w.Code, tc.want)
			}
		}
	}
}
