package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"appen/vie-etu-api/internal/httpapi"
)

func TestNewMux_SwaggerDevOnly(t *testing.T) {
	req := func(mux http.Handler) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/swagger/index.html", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		return rec
	}

	t.Run("swagger absent en production", func(t *testing.T) {
		rec := req(httpapi.NewMux(stubPinger{}, "production", nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("code = %d, want 404 (swagger ne doit pas etre expose en prod)", rec.Code)
		}
	})

	t.Run("swagger present en dev", func(t *testing.T) {
		rec := req(httpapi.NewMux(stubPinger{}, "dev", nil))
		if rec.Code != http.StatusOK {
			t.Errorf("code = %d, want 200 (swagger doit etre expose en dev)", rec.Code)
		}
	})
}

func TestNewMux_HealthToujoursPresent(t *testing.T) {
	for _, env := range []string{"dev", "production"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/health", nil)
		httpapi.NewMux(stubPinger{}, env, nil).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("env=%s: /health code = %d, want 200", env, rec.Code)
		}
	}
}
