package config

import (
	"bytes"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Email configure l'envoi des preuves de connexion. Deux modes : mailpit,
// collecteur local du pilote de développement, et smtp, relais TLS implicite
// pour un fournisseur transactionnel (Brevo et équivalents).
type Email struct {
	EmailKey, OTPKey                       []byte
	Domains                                []string
	SMTPPort, HTTPPort                     string
	SMTPHost, SMTPUser, SMTPPassword       string
	SMTPFrom, LinkOrigin                   string
	OTPSeconds, LinkSeconds, ResendSeconds int
	// TrustedProxies liste les proxys inverses dont X-Forwarded-For est lu
	// pour les limites par IP. Vide : l'adresse TCP du pair fait foi.
	TrustedProxies []netip.Prefix
	// SMTPRootCAs remplace les autorités du système pour vérifier le relais,
	// lu depuis IAM_SMTP_CA_FILE. Nil : autorités publiques du système. Sert
	// au collecteur de l'instance de développement partagée, dont le
	// certificat est signé par une autorité créée sur le serveur.
	SMTPRootCAs *x509.CertPool
}

var pilotDomain = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.example\.test$`)

// Domaine réel : labels DNS valides, au moins un point.
var relayDomain = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// Adresse d'expéditeur ASCII sans espace ni retour à la ligne : elle est
// écrite telle quelle dans l'enveloppe et l'en-tête From.
var senderAddress = regexp.MustCompile(`^[A-Za-z0-9_+-]+(\.[A-Za-z0-9_+-]+)*@[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// Origine HTTPS sans chemin ni requête, pour le lien de connexion.
var linkOrigin = regexp.MustCompile(`^https://[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$`)

const defaultLinkOrigin = "https://login.studysen.example.test"

func loadEmail(env string, file map[string]string) (*Email, error) {
	// IAM_EMAIL est un interrupteur de lancement, lu uniquement dans
	// l'environnement : sa valeur dans le fichier est ignorée.
	mode, _ := os.LookupEnv("IAM_EMAIL")
	if mode == "" {
		return nil, nil
	}
	if mode != "mailpit" && mode != "smtp" {
		return nil, errors.New("IAM_EMAIL doit valoir mailpit ou smtp")
	}
	if mode == "mailpit" && env != "dev" {
		return nil, errors.New("le pilote Mailpit est réservé au développement")
	}
	// Seules les variables du mode actif sont lues ; les autres sont ignorées.
	// IAM_EMAIL est un interrupteur de lancement, jamais lu depuis le fichier.
	allowed := map[string]bool{
		"IAM_EMAIL_KEY": true, "IAM_OTP_KEY": true, "IAM_DOMAINS": true,
		"IAM_OTP_TTL": true, "IAM_LINK_TTL": true, "IAM_RESEND_AFTER": true,
	}
	if mode == "mailpit" {
		allowed["MAILPIT_SMTP_PORT"] = true
		allowed["MAILPIT_HTTP_PORT"] = true
	} else {
		allowed["IAM_SMTP_HOST"] = true
		allowed["IAM_SMTP_PORT"] = true
		allowed["IAM_SMTP_USER"] = true
		allowed["IAM_SMTP_PASSWORD"] = true
		allowed["IAM_LINK_ORIGIN"] = true
		allowed["IAM_TRUSTED_PROXIES"] = true
		allowed["IAM_SMTP_FROM"] = true
		allowed["IAM_SMTP_CA_FILE"] = true
	}
	known := map[string]string{}
	for key, val := range file {
		if key == "IAM_EMAIL" {
			continue
		}
		if strings.HasPrefix(key, "IAM_") || strings.HasPrefix(key, "MAILPIT_") {
			if !allowed[key] {
				return nil, errors.New("paramètre IAM inconnu pour ce mode")
			}
			known[key] = val
		}
	}
	value := func(key, fallback string) string {
		if current, set := os.LookupEnv(key); set {
			return current
		}
		if v, ok := known[key]; ok {
			return v
		}
		return fallback
	}
	emailKey, err1 := hex.DecodeString(value("IAM_EMAIL_KEY", ""))
	otpKey, err2 := hex.DecodeString(value("IAM_OTP_KEY", ""))
	if err1 != nil || err2 != nil || len(emailKey) != 32 || len(otpKey) != 32 || bytes.Equal(emailKey, otpKey) ||
		bytes.Equal(emailKey, make([]byte, 32)) || bytes.Equal(otpKey, make([]byte, 32)) {
		return nil, errors.New("deux clés IAM indépendantes de 32 octets sont requises")
	}
	domains := strings.Split(value("IAM_DOMAINS", "campus.example.test"), ",")
	for _, domain := range domains {
		if mode == "mailpit" {
			if !pilotDomain.MatchString(domain) {
				return nil, errors.New("domaine hors pilote IAM")
			}
		} else if !relayDomain.MatchString(domain) || len(domain) > 253 {
			return nil, errors.New("domaine IAM invalide")
		}
	}
	otp, err1 := strconv.Atoi(value("IAM_OTP_TTL", "300"))
	link, err2 := strconv.Atoi(value("IAM_LINK_TTL", "600"))
	resend, err3 := strconv.Atoi(value("IAM_RESEND_AFTER", "60"))
	if err1 != nil || err2 != nil || err3 != nil || otp < 1 || otp > 600 || link < 1 || link > 900 || resend < 1 || resend > 900 {
		return nil, errors.New("durées IAM invalides")
	}
	out := &Email{EmailKey: emailKey, OTPKey: otpKey, Domains: domains,
		OTPSeconds: otp, LinkSeconds: link, ResendSeconds: resend,
		LinkOrigin: value("IAM_LINK_ORIGIN", defaultLinkOrigin)}
	if !linkOrigin.MatchString(out.LinkOrigin) {
		return nil, errors.New("IAM_LINK_ORIGIN doit être une origine HTTPS sans chemin")
	}
	// En production, les liens et les domaines fictifs du pilote sont refusés.
	if env == "production" {
		if strings.HasSuffix(out.LinkOrigin, ".example.test") {
			return nil, errors.New("IAM_LINK_ORIGIN réelle requise en production")
		}
		for _, domain := range domains {
			if strings.HasSuffix(domain, ".example.test") {
				return nil, errors.New("domaine IAM fictif refusé en production")
			}
		}
	}
	if mode == "mailpit" {
		port := value("MAILPIT_SMTP_PORT", "11025")
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, errors.New("port SMTP invalide")
		}
		httpPort := value("MAILPIT_HTTP_PORT", "18025")
		h, err := strconv.ParseUint(httpPort, 10, 16)
		if err != nil || h == 0 {
			return nil, errors.New("port HTTP Mailpit invalide")
		}
		out.SMTPPort, out.HTTPPort = port, httpPort
		return out, nil
	}
	host := value("IAM_SMTP_HOST", "")
	if host == "" || strings.ContainsAny(host, "/:@ \t") || len(host) > 253 {
		return nil, errors.New("IAM_SMTP_HOST requis et invalide")
	}
	user, password := value("IAM_SMTP_USER", ""), value("IAM_SMTP_PASSWORD", "")
	if user == "" || password == "" || len(user) > 254 || len(password) > 512 {
		return nil, errors.New("identifiants du relais SMTP requis")
	}
	port := value("IAM_SMTP_PORT", "465")
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return nil, errors.New("port SMTP invalide")
	}
	if raw := value("IAM_TRUSTED_PROXIES", ""); raw != "" {
		for _, item := range strings.Split(raw, ",") {
			prefix, err := netip.ParsePrefix(item)
			if err != nil || prefix != prefix.Masked() || prefix.Bits() == 0 {
				return nil, errors.New("IAM_TRUSTED_PROXIES doit lister des réseaux CIDR stricts")
			}
			out.TrustedProxies = append(out.TrustedProxies, prefix)
		}
	}
	if path := value("IAM_SMTP_CA_FILE", ""); path != "" {
		// Chemin absolu et canonique, comme le socket de DATABASE_URL.
		clean := filepath.Clean(path)
		pem, err := os.ReadFile(clean)
		out.SMTPRootCAs = x509.NewCertPool()
		if !filepath.IsAbs(path) || clean != path || err != nil || !out.SMTPRootCAs.AppendCertsFromPEM(pem) {
			return nil, errors.New("IAM_SMTP_CA_FILE doit désigner par un chemin absolu un fichier PEM d'autorités")
		}
	}
	out.SMTPHost, out.SMTPUser, out.SMTPPassword = host, user, password
	out.SMTPPort = port
	// L'expéditeur doit appartenir à un domaine authentifié auprès du relais
	// (SPF, DKIM) : en production, il est explicite, jamais déduit des
	// domaines étudiants.
	from := value("IAM_SMTP_FROM", "")
	if from == "" && env == "production" {
		return nil, errors.New("IAM_SMTP_FROM requis en production")
	}
	if from == "" {
		from = "no-reply@" + domains[0]
	}
	if len(from) > 254 || !senderAddress.MatchString(from) || (env == "production" && strings.HasSuffix(from, ".example.test")) {
		return nil, errors.New("IAM_SMTP_FROM invalide")
	}
	out.SMTPFrom = from
	return out, nil
}
