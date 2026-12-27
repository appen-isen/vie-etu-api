// Tests black-box : package externe, seule l'API publique de httpapi est testee.
package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/httpapi"
)

type stubPinger struct{ err error }

func (s stubPinger) Ping(context.Context) error { return s.err }

func (s stubPinger) Begin(context.Context) (pgx.Tx, error) {
	return nil, errors.New("base indisponible")
}

func TestHealthHandler(t *testing.T) {
	cases := []struct {
		name       string
		pingErr    error
		env        string
		wantCode   int
		wantStatus string
		wantEnv    string
	}{
		{name: "db joignable en dev", pingErr: nil, env: "dev", wantCode: http.StatusOK, wantStatus: "ok", wantEnv: "developpement"},
		{name: "db joignable en production", pingErr: nil, env: "production", wantCode: http.StatusOK, wantStatus: "ok", wantEnv: "production"},
		{name: "db injoignable", pingErr: errors.New("connexion refusee"), env: "production", wantCode: http.StatusServiceUnavailable, wantStatus: "db_unreachable", wantEnv: "production"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/health", nil)
			rec := httptest.NewRecorder()

			httpapi.HealthHandler(stubPinger{err: c.pingErr}, c.env).ServeHTTP(rec, req)

			if rec.Code != c.wantCode {
				t.Errorf("code = %d, want %d", rec.Code, c.wantCode)
			}

			var body map[string]string
			if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
				t.Fatalf("JSON invalide: %v", err)
			}
			if body["status"] != c.wantStatus {
				t.Errorf("status = %q, want %q", body["status"], c.wantStatus)
			}
			if body["environnement"] != c.wantEnv {
				t.Errorf("environnement = %q, want %q", body["environnement"], c.wantEnv)
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", ct)
			}
		})
	}
}
