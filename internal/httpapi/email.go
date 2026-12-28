package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"appen/vie-etu-api/internal/config"
	"appen/vie-etu-api/internal/identity"
	"appen/vie-etu-api/internal/profiles"
)

// registerDevContext sert une paire contexte valide, sans état serveur, pour
// la recette locale. Absente du contrat OpenAPI et de la production.
func registerDevContext(mux *http.ServeMux) {
	mux.HandleFunc("GET /dev/context", func(w http.ResponseWriter, _ *http.Request) {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			writeAPIError(w, err)
			return
		}
		sum := sha256.Sum256(raw)
		writeStatus(w, http.StatusOK, map[string]string{
			"context_secret": base64.RawURLEncoding.EncodeToString(raw),
			"context_hash":   base64.RawURLEncoding.EncodeToString(sum[:]),
		})
	})
}

func registerEmail(mux *http.ServeMux, db Database, cfg *config.Email) {
	mux.HandleFunc("POST /v1/auth/email/challenges", func(w http.ResponseWriter, r *http.Request) {
		var address, binding string
		if err := decodeObject(w, r, map[string]any{"email": &address, "context_hash": &binding}); err != nil {
			writeAPIError(w, err)
			return
		}
		var d identity.Delivery
		err := emailTransaction(db, r, cfg.TrustedProxies, func(ctx context.Context, tx pgx.Tx, ip string) error {
			var err error
			d, err = identity.RequestEmail(ctx, tx, cfg, ip, address, binding)
			return err
		})
		if err != nil {
			writeAPIError(w, err)
			return
		}

		// Aucun secret hors mémoire dans l'API. Une coupure après le commit
		// laisse le défi inutilisable tant que le relais n'a pas confirmé.
		sendErr := d.Send(r.Context(), cfg)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
		defer cancel()
		err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			return d.RecordDelivery(ctx, tx, w.Header().Get("X-Request-ID"), sendErr == nil)
		})
		if sendErr != nil || err != nil {
			writeAPIError(w, errors.Join(sendErr, err))
			return
		}
		writeStatus(w, http.StatusAccepted, d)
	})
	mux.HandleFunc("POST /v1/auth/email/verify", func(w http.ResponseWriter, r *http.Request) {
		var p identity.EmailProof
		if err := decodeObject(w, r, map[string]any{
			"challenge_id": &p.ID, "context_secret": &p.ContextSecret, "otp": &p.OTP,
			"link_token": &p.LinkToken, "confirmed": &p.Confirmed,
		}); err != nil {
			writeAPIError(w, err)
			return
		}
		var result identity.Continuation
		var required bool
		err := emailTransaction(db, r, cfg.TrustedProxies, func(ctx context.Context, tx pgx.Tx, ip string) error {
			var err error
			result, err = identity.VerifyEmail(ctx, tx, cfg, ip, w.Header().Get("X-Request-ID"), p)
			if err != nil {
				return err
			}
			me, err := profiles.Me(ctx, tx, result.UserID)
			required = me.OnboardingRequired
			return err
		})
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeStatus(w, http.StatusOK, map[string]any{"continuation_token": result.Token, "expires_at": result.ExpiresAt.UTC(),
			"profile_required": required, "can_register_passkey": false})
	})
}

// Les refus et les limites consomment des essais. Un échec de commit prévaut
// sur le résultat métier, y compris si une preuve venait d'être validée.
func emailTransaction(db Database, r *http.Request, trusted []netip.Prefix, fn func(context.Context, pgx.Tx, string) error) error {
	client, err := clientIP(r, trusted)
	if err != nil || r.URL.RawQuery != "" {
		return identity.ErrEmailInput
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var refusal error
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		err := fn(ctx, tx, client.String())
		if _, limited := errors.AsType[*identity.Limited](err); limited || errors.Is(err, identity.ErrInvalidProof) {
			refusal = err
			return nil
		}
		return err
	})
	if err != nil {
		return err
	}
	return refusal
}

// clientIP retient l'adresse du pair, sauf derrière un proxy de confiance :
// X-Forwarded-For est alors lu de droite à gauche jusqu'à la première
// adresse hors des proxys déclarés. Un client direct ne peut rien forger.
func clientIP(r *http.Request, trusted []netip.Prefix) (netip.Addr, error) {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, err
	}
	addr := peer.Addr().Unmap()
	isTrusted := func(a netip.Addr) bool {
		for _, p := range trusted {
			if p.Contains(a) {
				return true
			}
		}
		return false
	}
	if !isTrusted(addr) {
		return addr, nil
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop := strings.TrimSpace(hops[i])
		if hop == "" {
			continue
		}
		next, err := netip.ParseAddr(hop)
		if err != nil {
			return netip.Addr{}, err
		}
		addr = next.Unmap()
		if !isTrusted(addr) {
			return addr, nil
		}
	}
	return addr, nil
}
