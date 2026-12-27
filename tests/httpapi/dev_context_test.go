package httpapi_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"appen/vie-etu-api/internal/config"
	"appen/vie-etu-api/internal/httpapi"
)

// L'aide de recette IAM n'existe que dans le pilote de développement.
func TestDevContextDevOnly(t *testing.T) {
	pilot := &config.Email{Domains: []string{"campus.example.test"}}
	for _, tc := range []struct {
		name  string
		env   string
		email *config.Email
		code  int
	}{
		{"dev sans pilote", "dev", nil, http.StatusNotFound},
		{"production sans pilote", "production", nil, http.StatusNotFound},
		{"production avec configuration email", "production", pilot, http.StatusNotFound},
		{"dev avec pilote", "dev", pilot, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := httpapi.NewMux(stubPinger{}, tc.env, tc.email)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/dev/context", nil))
			if rec.Code != tc.code {
				t.Fatalf("code %d, attendu %d", rec.Code, tc.code)
			}
			if tc.code != http.StatusOK {
				return
			}
			var pair struct {
				Secret string `json:"context_secret"`
				Hash   string `json:"context_hash"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &pair); err != nil {
				t.Fatal(err)
			}
			raw, err := base64.RawURLEncoding.Strict().DecodeString(pair.Secret)
			if err != nil || len(raw) != 32 {
				t.Fatal("secret de contexte invalide")
			}
			digest, err := base64.RawURLEncoding.Strict().DecodeString(pair.Hash)
			if err != nil || len(digest) != 32 {
				t.Fatal("empreinte de contexte invalide")
			}
			sum := sha256.Sum256(raw)
			if string(sum[:]) != string(digest) {
				t.Fatal("empreinte différente du secret")
			}
		})
	}
}
