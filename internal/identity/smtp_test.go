package identity

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	"appen/vie-etu-api/internal/config"
)

// relayAuthority crée une autorité et un certificat de relais pour localhost.
func relayAuthority(t *testing.T) (*x509.CertPool, tls.Certificate) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "autorité de test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), DNSNames: []string{"localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	return pool, tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// fakeRelay accepte une session SMTP sur TLS implicite et renvoie, par le
// canal, le destinataire d'un message accepté ou une chaîne vide si la
// session échoue.
func fakeRelay(t *testing.T, cert tls.Certificate) (string, <-chan string) {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			got <- ""
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		r, rcpt := bufio.NewReader(conn), ""
		reply := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
		reply("220 relais de test")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				got <- ""
				return
			}
			cmd := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(cmd, "EHLO"):
				reply("250-localhost\r\n250 AUTH PLAIN")
			case strings.HasPrefix(cmd, "AUTH PLAIN"):
				reply("235 ok")
			case strings.HasPrefix(cmd, "MAIL FROM"):
				reply("250 ok")
			case strings.HasPrefix(cmd, "RCPT TO"):
				rcpt = strings.TrimSpace(line[len("RCPT TO:"):])
				reply("250 ok")
			case cmd == "DATA":
				reply("354 suite")
				for {
					body, err := r.ReadString('\n')
					if err != nil {
						got <- ""
						return
					}
					if body == ".\r\n" {
						break
					}
				}
				// Message accepté : Send ne demande pas QUIT.
				reply("250 ok")
				got <- rcpt
				return
			default:
				reply("500 inconnu")
			}
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port, got
}

func TestSendRelayAuthority(t *testing.T) {
	pool, cert := relayAuthority(t)
	cfg := func(roots *x509.CertPool, port string) *config.Email {
		return &config.Email{SMTPHost: "localhost", SMTPPort: port, SMTPUser: "compte", SMTPPassword: "cle",
			SMTPFrom: "no-reply@dev.studysen.fr", LinkOrigin: "https://dev.studysen.fr", SMTPRootCAs: roots}
	}
	d := Delivery{address: "ana@etu.dev.studysen.fr", otp: "123456", link: "lien"}

	t.Run("autorité publique seule : relais refusé", func(t *testing.T) {
		port, got := fakeRelay(t, cert)
		err := d.Send(t.Context(), cfg(nil, port))
		var unknown x509.UnknownAuthorityError
		if !errors.As(err, &unknown) {
			t.Fatalf("relais à autorité inconnue accepté ou mauvaise erreur : %v", err)
		}
		if rcpt := <-got; rcpt != "" {
			t.Fatal("courriel remis malgré un certificat non vérifié")
		}
	})
	t.Run("autorité dédiée : courriel remis", func(t *testing.T) {
		port, got := fakeRelay(t, cert)
		if err := d.Send(t.Context(), cfg(pool, port)); err != nil {
			t.Fatal(err)
		}
		if rcpt := <-got; rcpt != "<ana@etu.dev.studysen.fr>" {
			t.Fatalf("destinataire reçu : %q", rcpt)
		}
	})
}
