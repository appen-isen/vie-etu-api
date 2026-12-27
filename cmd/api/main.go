// Command api démarre le serveur HTTP Studysen.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"appen/vie-etu-api/internal/config"
	"appen/vie-etu-api/internal/database"
	"appen/vie-etu-api/internal/httpapi"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				a.Value = slog.TimeValue(a.Value.Time().UTC())
			}
			return a
		},
	})))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop()
	if err != nil {
		slog.Error("arrêt de l'API", "erreur", err)
		os.Exit(1)
	}
	slog.Info("API arrêtée")
}

func run(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	startup, cancel := context.WithTimeout(ctx, 5*time.Second)
	pool, err := database.NewPool(startup, cfg.DatabaseURL)
	cancel()
	if err != nil {
		return err
	}
	defer pool.Close()

	host := ""
	if cfg.Env == "dev" {
		host = "127.0.0.1"
	}
	srv := &http.Server{
		Addr:              net.JoinHostPort(host, cfg.HTTPPort),
		Handler:           httpapi.NewMux(pool, cfg.Env, cfg.Email),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", srv.Addr)
	if err != nil {
		return err
	}
	slog.Info("API en écoute", "env", cfg.Env, "adresse", listener.Addr().String())
	if cfg.Env == "dev" {
		logLocalLinks(cfg, listener.Addr().String())
	}
	return serve(ctx, srv, listener)
}

// logLocalLinks présente les points d'accès du poste de développement.
// Sortie JSON comme les autres journaux : les tests les analysent ligne à ligne.
func logLocalLinks(cfg config.Config, addr string) {
	base := "http://" + addr
	attrs := []any{
		"api", base,
		"swagger", base + "/swagger/index.html",
		"sondes", base + "/live et " + base + "/health",
		"postgres", dbHost(cfg.DatabaseURL),
		"adminer", "http://127.0.0.1:18081 (make db-ui)",
		"db-shell", "make db-shell",
	}
	if cfg.Email != nil {
		if cfg.Email.HTTPPort != "" {
			attrs = append(attrs, "mailpit", "http://127.0.0.1:"+cfg.Email.HTTPPort)
		}
		if cfg.Email.SMTPHost != "" {
			attrs = append(attrs, "smtp", cfg.Email.SMTPHost+":"+cfg.Email.SMTPPort)
		}
		if cfg.Env == "dev" {
			attrs = append(attrs, "dev-context", base+"/dev/context")
		}
	}
	slog.Info("liens locaux", attrs...)
}

func dbHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "?"
	}
	return u.Host
}

func serve(ctx context.Context, srv *http.Server, listener net.Listener) error {
	// Une erreur d'acceptation arrête l'écoute, mais les requêtes déjà
	// acceptées utilisent encore le pool. Les laisser finir comme sur SIGTERM.
	stopping, stop := context.WithCancel(ctx)
	defer stop()
	served := make(chan error, 1)
	go func() {
		err := srv.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		served <- err
		stop()
	}()

	<-stopping.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	drainErr := drain(shutdown, srv)
	return errors.Join(<-served, drainErr)
}

// Un client bloqué ne doit pas empêcher la libération du pool.
func drain(ctx context.Context, srv *http.Server) error {
	if err := srv.Shutdown(ctx); err != nil {
		return errors.Join(err, srv.Close())
	}
	return nil
}
