package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"appen/vie-etu-api/internal/httpapi"
)

type blockedDB struct {
	stubPinger
	calls int
}

func (db *blockedDB) Ping(ctx context.Context) error {
	db.calls++
	<-ctx.Done()
	return ctx.Err()
}

func TestProbeDeadlines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := new(blockedDB)
		mux := httpapi.NewMux(db, "production", nil)
		start := time.Now()
		live := httptest.NewRecorder()
		mux.ServeHTTP(live, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/live", nil))
		if live.Code != 200 || db.calls != 0 {
			t.Fatal("/live dépend de PostgreSQL")
		}

		health := httptest.NewRecorder()
		mux.ServeHTTP(health, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/health", nil))
		if health.Code != 503 || db.calls != 1 || time.Since(start) != 2*time.Second {
			t.Fatalf("expiration incorrecte: code=%d appels=%d durée=%s", health.Code, db.calls, time.Since(start))
		}

		canceled, cancel := context.WithCancel(t.Context())
		cancel()
		start = time.Now()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(canceled, http.MethodGet, "/health", nil))
		if rec.Code != 503 || db.calls != 2 || time.Since(start) != 0 {
			t.Fatal("annulation de la requête ignorée")
		}
	})
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := new(bytes.Buffer)
	original := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(original) })
	return buf
}

func TestAccessLog(t *testing.T) {
	logs := captureLogs(t)
	mux := httpapi.NewMux(stubPinger{errors.New("secret-pg")}, "production", nil)
	for _, tc := range []struct {
		method, path, pattern string
		code                  int
	}{
		{"GET", "/health?token=secret-query", "GET /health", 503},
		{"GET", "/live", "GET /live", 200},
		{"POST", "/health", "", 405},
		{"GET", "/secret-path", "", 404},
	} {
		logs.Reset()
		req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, strings.NewReader("secret-body"))
		req.Header.Set("Authorization", "Bearer secret-token")
		req.Header.Set("X-Request-ID", "secret-id")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if strings.Contains(logs.String()+rec.Body.String(), "secret") {
			t.Fatal("donnée sensible divulguée")
		}
		var event map[string]any
		if err := json.Unmarshal(logs.Bytes(), &event); err != nil {
			t.Fatal(err)
		}
		id := rec.Header().Get("X-Request-ID")
		if id == "" || event["request_id"] != id || event["route"] != tc.pattern || event["method"] != tc.method ||
			rec.Code != tc.code || event["status"] != float64(tc.code) || event["duration_us"] == nil {
			t.Fatalf("journal incorrect pour %s %s: %v", tc.method, tc.path, event)
		}
	}
}

type disconnectedWriter struct {
	http.ResponseWriter
}

func (disconnectedWriter) Write([]byte) (int, error) {
	return 0, errors.New("secret-write")
}

func TestWriteFailure(t *testing.T) {
	logs := captureLogs(t)
	mux := httpapi.NewMux(stubPinger{}, "dev", nil)
	for _, path := range []string{"/live", "/health", "/swagger/doc.json"} {
		logs.Reset()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(disconnectedWriter{rec}, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		id := rec.Header().Get("X-Request-ID")
		if id == "" || strings.Count(logs.String(), id) != 2 || !strings.Contains(logs.String(), `"level":"WARN"`) ||
			strings.Contains(logs.String(), "secret-write") || rec.Body.Len() != 0 {
			t.Errorf("%s: échec d'écriture mal traité", path)
		}
	}
}

func TestConcurrentRequests(t *testing.T) {
	mux := httpapi.NewMux(stubPinger{}, "dev", nil)
	const count = 32
	ids := make([]string, count)
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/health", nil))
			if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("sonde %d incorrecte", i)
			}
			ids[i] = rec.Header().Get("X-Request-ID")
		})
	}
	wg.Wait()
	seen := make(map[string]bool)
	for _, id := range ids {
		if id == "" || seen[id] {
			t.Fatal("identifiant manquant ou partagé entre requêtes")
		}
		seen[id] = true
	}
}
