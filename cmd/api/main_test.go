package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type failedListener struct{ closed bool }

func (*failedListener) Accept() (net.Conn, error) { return nil, net.ErrClosed }
func (*failedListener) Addr() net.Addr            { return &net.TCPAddr{} }
func (l *failedListener) Close() error {
	l.closed = true
	return nil
}

func TestServeDrainsOnListenerFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	listener := new(failedListener)
	server := &http.Server{ReadHeaderTimeout: time.Second}
	shutdown := make(chan struct{})
	server.RegisterOnShutdown(func() { close(shutdown) })
	if err := serve(ctx, server, listener); !errors.Is(err, net.ErrClosed) || !listener.closed {
		t.Fatalf("échec de l'écoute perdu ou listener non fermé: %v", err)
	}
	select {
	case <-shutdown:
	case <-ctx.Done():
		t.Fatal("arrêt HTTP non déclenché à la perte de l'écoute")
	}
}

func TestRunRejectsInvalidConfiguration(t *testing.T) {
	t.Setenv("APP_ENV", "inconnu")
	if err := run(t.Context()); err == nil || !strings.Contains(err.Error(), "APP_ENV") {
		t.Fatal("configuration invalide acceptée")
	}
}

func TestDrainClosesActiveConnectionWhenDeadlineExpired(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started := make(chan struct{})
	interrupted := make(chan struct{})
	server := httptest.NewTestServer(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
			close(interrupted)
		case <-ctx.Done():
		}
	}))

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://example.com/", nil)
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		resp, err := server.Client().Do(request)
		if err == nil {
			err = resp.Body.Close()
		}
		result <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("requête de test non reçue")
	}
	expired, stop := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer stop()
	if err := drain(expired, server.Config); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expiration non signalée: %v", err)
	}
	// La fermeture est observée indépendamment par le client et le handler.
	// Attendre les deux avant que le nettoyage du test annule son propre contexte.
	select {
	case <-interrupted:
	case <-ctx.Done():
		t.Fatal("le serveur n'a pas annulé la requête")
	}
	if err := <-result; err == nil || ctx.Err() != nil {
		t.Fatal("la requête aurait dû être interrompue par le serveur")
	}
}

func TestRunCanceledBeforeConnection(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("HTTP_PORT", "8080")
	t.Setenv("DATABASE_URL", "postgres://user:secret@127.0.0.1:1/db?sslmode=verify-full")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("annulation non propagée: %v", err)
	}
}
