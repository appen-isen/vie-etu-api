// Tests de configuration en répertoire isolé.
package config_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"appen/vie-etu-api/internal/config"
)

const devURL = "postgres://dev:dev@localhost:5432/vieetu"

func prepare(t *testing.T, env, file string) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("APP_ENV", env)
	for _, key := range []string{"DATABASE_URL", "HTTP_PORT", "IAM_EMAIL", "IAM_DOMAINS", "IAM_EMAIL_KEY", "IAM_OTP_KEY", "IAM_OTP_TTL", "IAM_LINK_TTL", "IAM_RESEND_AFTER", "MAILPIT_SMTP_PORT", "MAILPIT_HTTP_PORT", "IAM_SMTP_HOST", "IAM_SMTP_PORT", "IAM_SMTP_USER", "IAM_SMTP_PASSWORD", "IAM_LINK_ORIGIN", "IAM_SMTP_CA_FILE"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	if file != "" {
		if err := os.WriteFile(".env", []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLoad(t *testing.T) {
	const prodURL = "postgres://prod:secret@db.internal:5432/app?sslmode=verify-full"
	for _, tc := range []struct {
		name, env, file, injected, wantURL, wantPort string
	}{
		{"développement", "dev", "DATABASE_URL=" + devURL, "", devURL, "8080"},
		{"priorité du processus", "dev", "DATABASE_URL=invalid\nHTTP_PORT=65535", devURL, devURL, "65535"},
		{"production", "production", "", prodURL, prodURL, "8080"},
		{"production ignore le fichier", "production", "LIGNE INVALIDE", prodURL, prodURL, "8080"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prepare(t, tc.env, tc.file)
			if tc.injected != "" {
				t.Setenv("DATABASE_URL", tc.injected)
			}
			got, err := config.Load()
			if err != nil {
				t.Fatal(err)
			}
			if got.Env != tc.env || got.DatabaseURL != tc.wantURL || got.HTTPPort != tc.wantPort {
				t.Fatal("configuration inattendue")
			}
			if os.Getenv("DATABASE_URL") != tc.injected {
				t.Fatal("le chargement a modifié le processus")
			}
		})
	}
}

func TestLoadInvalid(t *testing.T) {
	for _, tc := range []struct{ name, env, file string }{
		{"absent", "", "DATABASE_URL=" + devURL},
		{"inconnu", "staging", "DATABASE_URL=" + devURL},
		{"sans fichier", "dev", ""},
		{"fichier mal formé", "dev", "LIGNE INVALIDE secret"},
		{"URL manquante", "production", "DATABASE_URL=" + devURL},
		{"protocole", "dev", "DATABASE_URL=http://user:secret@localhost/app"},
		{"hôte manquant", "dev", "DATABASE_URL=postgres:///app"},
		{"base manquante", "dev", "DATABASE_URL=postgres://user:secret@localhost/"},
		{"URL incorrecte", "dev", "DATABASE_URL=postgres://user:secret@localhost:port/app"},
		{"paramètre interdit", "dev", "DATABASE_URL=" + devURL + "?host=remote"},
		{"paramètre répété", "dev", "DATABASE_URL=" + devURL + "?sslmode=disable&sslmode=require"},
		{"base distante", "dev", "DATABASE_URL=postgres://user:secret@remote/db"},
		{"mode TLS inconnu", "dev", "DATABASE_URL=" + devURL + "?sslmode=x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prepare(t, tc.env, tc.file)
			if _, err := config.Load(); err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatal("erreur absente ou sensible")
			}
		})
	}
	for _, port := range []string{"0", "-1", "65536", "abc", " 80", "80:90", ""} {
		t.Run("port "+port, func(t *testing.T) {
			prepare(t, "dev", "DATABASE_URL="+devURL)
			t.Setenv("HTTP_PORT", port)
			if _, err := config.Load(); err == nil {
				t.Error("port invalide accepté")
			}
		})
	}
}

func TestLoadPortMinimum(t *testing.T) {
	prepare(t, "dev", "DATABASE_URL="+devURL+"\nHTTP_PORT=80")
	t.Setenv("HTTP_PORT", "1")
	cfg, err := config.Load()
	if err != nil || cfg.HTTPPort != "1" {
		t.Fatal("port minimal ou priorité incorrecte")
	}
}

func TestProductionRejectsPlaintext(t *testing.T) {
	prepare(t, "production", "")
	t.Setenv("DATABASE_URL", devURL+"?sslmode=disable")
	if _, err := config.Load(); err == nil {
		t.Fatal("connexion sans TLS acceptée en production")
	}
}

func TestDatabaseSocket(t *testing.T) {
	const socketURL = "postgres://api:secret@/app?host=/run/postgresql"
	for _, env := range []string{"dev", "production"} {
		t.Run("accepté en "+env, func(t *testing.T) {
			prepare(t, env, "DATABASE_URL="+socketURL)
			if env == "production" {
				t.Setenv("DATABASE_URL", socketURL)
			}
			cfg, err := config.Load()
			if err != nil || cfg.DatabaseURL != socketURL {
				t.Fatalf("socket local refusé : %v", err)
			}
		})
	}
	for name, raw := range map[string]string{
		"hôte et socket":       "postgres://api:secret@remote/app?host=/run/postgresql",
		"port et socket":       "postgres://api:secret@:5432/app?host=/run/postgresql",
		"chemin relatif":       "postgres://api:secret@/app?host=run/postgresql",
		"chemin non canonique": "postgres://api:secret@/app?host=/run/../etc",
		"caractère spécial":    "postgres://api:secret@/app?host=/run/post%00gres",
		"socket et sslmode":    "postgres://api:secret@/app?host=/run/postgresql&sslmode=disable",
		"socket répété":        "postgres://api:secret@/app?host=/run/a&host=/run/b",
		"sans hôte ni socket":  "postgres://api:secret@/app?sslmode=verify-full",
	} {
		t.Run(name, func(t *testing.T) {
			prepare(t, "production", "")
			t.Setenv("DATABASE_URL", raw)
			if _, err := config.Load(); err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatal("URL acceptée ou erreur sensible")
			}
		})
	}
}

func TestEmailPilot(t *testing.T) {
	prepare(t, "dev", "DATABASE_URL="+devURL+"\nIAM_EMAIL=mailpit")
	cfg, err := config.Load()
	if err != nil || cfg.Email != nil {
		t.Fatal("activation du pilote depuis .env")
	}
	t.Setenv("IAM_EMAIL", "mailpit")
	if _, err := config.Load(); err == nil {
		t.Fatal("lancement sans clés")
	}
	first, second := strings.Repeat("12", 32), strings.Repeat("34", 32)
	keys := "IAM_EMAIL_KEY=" + first + "\nIAM_OTP_KEY=" + second + "\n"
	if err := os.WriteFile(".env", []byte("DATABASE_URL="+devURL+"\n"+keys), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load()
	if err != nil || cfg.Email == nil || cfg.Email.OTPSeconds != 300 || cfg.Email.LinkSeconds != 600 || cfg.Email.ResendSeconds != 60 ||
		cfg.Email.SMTPPort != "11025" || cfg.Email.HTTPPort != "18025" || cfg.Email.Domains[0] != "campus.example.test" {
		t.Fatal("paramètres par défaut du pilote invalides")
	}
	for _, tc := range []struct{ key, val string }{
		{"IAM_EMAIL", "smtp"}, {"IAM_DOMAINS", "example.org"}, {"IAM_DOMAINS", "campus.example.test.invalid"},
		{"IAM_EMAIL_KEY", "bad"}, {"IAM_OTP_KEY", first}, {"IAM_EMAIL_KEY", strings.Repeat("0", 64)},
		{"MAILPIT_SMTP_PORT", "65536"}, {"MAILPIT_HTTP_PORT", "0"}, {"IAM_OTP_TTL", "0"}, {"IAM_LINK_TTL", "901"}, {"IAM_RESEND_AFTER", "invalide"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Setenv(tc.key, tc.val)
			if _, err := config.Load(); err == nil || strings.Contains(err.Error(), first) {
				t.Fatal("configuration IAM invalide acceptée ou clé divulguée")
			}
		})
	}
	t.Setenv("IAM_DOMAINS", "alpha.example.test,beta.example.test")
	t.Setenv("IAM_OTP_TTL", "120")
	cfg, err = config.Load()
	if err != nil || cfg.Email.OTPSeconds != 120 || len(cfg.Email.Domains) != 2 {
		t.Fatal("surcharges ignorées")
	}
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", devURL+"?sslmode=verify-full")
	if _, err := config.Load(); err == nil {
		t.Fatal("pilote autorisé en production")
	}
}

func TestEmailSMTP(t *testing.T) {
	first, second := strings.Repeat("12", 32), strings.Repeat("34", 32)
	set := func(t *testing.T) {
		t.Helper()
		t.Setenv("IAM_EMAIL", "smtp")
		t.Setenv("IAM_EMAIL_KEY", first)
		t.Setenv("IAM_OTP_KEY", second)
		t.Setenv("IAM_DOMAINS", "etu.isen-ouest.fr")
		t.Setenv("IAM_SMTP_HOST", "smtp-relay.brevo.com")
		t.Setenv("IAM_SMTP_USER", "compte@example.org")
		t.Setenv("IAM_SMTP_PASSWORD", "cle-smtp")
	}
	check := func(t *testing.T) {
		t.Helper()
		cfg, err := config.Load()
		if err != nil || cfg.Email == nil {
			t.Fatal("mode SMTP refusé")
		}
		got := cfg.Email
		if got.SMTPHost != "smtp-relay.brevo.com" || got.SMTPPort != "465" || got.SMTPUser != "compte@example.org" ||
			got.SMTPPassword != "cle-smtp" || got.SMTPFrom != "no-reply@etu.isen-ouest.fr" ||
			got.HTTPPort != "" || got.LinkOrigin != "https://login.studysen.example.test" {
			t.Fatal("paramètres du relais invalides")
		}
	}
	for _, env := range []string{"dev", "production"} {
		t.Run(env, func(t *testing.T) {
			prepare(t, env, "DATABASE_URL="+devURL)
			set(t)
			if env == "production" {
				t.Setenv("DATABASE_URL", "postgres://prod:secret@db.internal:5432/app?sslmode=verify-full")
				// Les liens et domaines fictifs du pilote sont refusés en production.
				if _, err := config.Load(); err == nil {
					t.Fatal("origine de lien fictive acceptée en production")
				}
				t.Setenv("IAM_LINK_ORIGIN", "https://studysen.isen-ouest.fr")
				t.Setenv("IAM_DOMAINS", "etu.isen-ouest.fr,campus.example.test")
				if _, err := config.Load(); err == nil {
					t.Fatal("domaine fictif accepté en production")
				}
				t.Setenv("IAM_DOMAINS", "etu.isen-ouest.fr")
				t.Setenv("IAM_TRUSTED_PROXIES", "10.89.40.0/24,fd00::/64")
				// L'expéditeur n'est jamais déduit du domaine étudiant en production.
				if _, err := config.Load(); err == nil {
					t.Fatal("expéditeur implicite accepté en production")
				}
				t.Setenv("IAM_SMTP_FROM", "no-reply@studysen.fr")
				cfg, err := config.Load()
				if err != nil || cfg.Email.LinkOrigin != "https://studysen.isen-ouest.fr" || len(cfg.Email.TrustedProxies) != 2 ||
					cfg.Email.SMTPFrom != "no-reply@studysen.fr" {
					t.Fatal("relais SMTP réel refusé en production")
				}
				return
			}
			check(t)
		})
	}
	t.Run("fichier en développement", func(t *testing.T) {
		prepare(t, "dev", "DATABASE_URL="+devURL+"\nIAM_EMAIL_KEY="+first+"\nIAM_OTP_KEY="+second+
			"\nIAM_DOMAINS=etu.isen-ouest.fr\nIAM_SMTP_HOST=smtp-relay.brevo.com\nIAM_SMTP_USER=compte@example.org\nIAM_SMTP_PASSWORD=cle-smtp\n")
		t.Setenv("IAM_EMAIL", "smtp")
		check(t)
	})
	t.Run("autorité du relais", func(t *testing.T) {
		prepare(t, "dev", "DATABASE_URL="+devURL)
		set(t)
		cfg, err := config.Load()
		if err != nil || cfg.Email.SMTPRootCAs != nil {
			t.Fatal("autorités publiques remplacées sans IAM_SMTP_CA_FILE")
		}
		dir := t.TempDir()
		ca := dir + "/relais-ca.pem"
		if err := os.WriteFile(ca, testAuthorityPEM(t), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("IAM_SMTP_CA_FILE", ca)
		if cfg, err := config.Load(); err != nil || cfg.Email.SMTPRootCAs == nil {
			t.Fatalf("autorité dédiée refusée : %v", err)
		}
		notPEM := dir + "/texte.pem"
		if err := os.WriteFile(notPEM, []byte("pas un certificat"), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"relais-ca.pem", dir + "/./relais-ca.pem", dir + "/absent.pem", notPEM} {
			t.Setenv("IAM_SMTP_CA_FILE", path)
			if _, err := config.Load(); err == nil {
				t.Fatalf("IAM_SMTP_CA_FILE=%s accepté", path)
			}
		}
		t.Setenv("IAM_SMTP_CA_FILE", "")
		t.Setenv("IAM_EMAIL", "mailpit")
		t.Setenv("IAM_DOMAINS", "campus.example.test")
		if err := os.WriteFile(".env", []byte("DATABASE_URL="+devURL+"\nIAM_SMTP_CA_FILE="+ca+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := config.Load(); err == nil {
			t.Fatal("IAM_SMTP_CA_FILE accepté hors du mode smtp")
		}
	})
	for _, tc := range []struct{ key, val string }{
		{"IAM_SMTP_HOST", ""}, {"IAM_SMTP_HOST", "smtp://hote"}, {"IAM_SMTP_HOST", "hote:465"},
		{"IAM_SMTP_USER", ""}, {"IAM_SMTP_PASSWORD", ""}, {"IAM_SMTP_PORT", "0"}, {"IAM_SMTP_PORT", "65536"},
		{"IAM_DOMAINS", "example"}, {"IAM_DOMAINS", "exa_mple.fr"},
		{"IAM_LINK_ORIGIN", "http://insecure.example.org"}, {"IAM_LINK_ORIGIN", "https://hote/chemin"},
		{"IAM_TRUSTED_PROXIES", "10.89.40.1/24"}, {"IAM_TRUSTED_PROXIES", "0.0.0.0/0"}, {"IAM_TRUSTED_PROXIES", "proxy"},
		{"IAM_TRUSTED_PROXIES", "10.89.40.0/24,"},
		{"IAM_SMTP_FROM", "no-reply@studysen.fr\r\nBcc: x@evil.example"}, {"IAM_SMTP_FROM", "Studysen <no-reply@studysen.fr>"},
		{"IAM_SMTP_FROM", "no-reply"}, {"IAM_SMTP_FROM", "é@studysen.fr"},
	} {
		t.Run("refus "+tc.key+"="+tc.val, func(t *testing.T) {
			prepare(t, "dev", "DATABASE_URL="+devURL)
			set(t)
			t.Setenv(tc.key, tc.val)
			if _, err := config.Load(); err == nil || strings.Contains(err.Error(), "cle-smtp") {
				t.Fatal("configuration SMTP invalide acceptée ou secret divulgué")
			}
		})
	}
}

// testAuthorityPEM rend une autorité auto-signée au format PEM.
func testAuthorityPEM(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "relais de test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
