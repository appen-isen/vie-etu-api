package identity

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/smtp"
	"time"

	"appen/vie-etu-api/internal/config"
)

// Send dépose le courriel via le collecteur local du pilote ou le relais TLS
// configuré. L'adresse du lien ne dépend ni de Host ni d'une destination
// choisie par le client.
func (d Delivery) Send(ctx context.Context, cfg *config.Email) (err error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	sender, subject := "studysen@notify.example.test", "Connexion Studysen (pilote)"
	host := "127.0.0.1"
	var conn net.Conn
	if cfg.SMTPHost == "" {
		conn, err = new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort(host, cfg.SMTPPort))
	} else {
		sender, subject = cfg.SMTPFrom, "Connexion Studysen"
		host = cfg.SMTPHost
		dialer := &tls.Dialer{Config: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, RootCAs: cfg.SMTPRootCAs}}
		conn, err = dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, cfg.SMTPPort))
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	deadline, _ := ctx.Deadline()
	if err = conn.SetDeadline(deadline); err != nil {
		return err
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	if cfg.SMTPHost != "" {
		if err = client.Auth(smtp.PlainAuth("", cfg.SMTPUser, cfg.SMTPPassword, host)); err != nil {
			return err
		}
	}
	if err = client.Mail(sender); err != nil {
		return err
	}
	if err = client.Rcpt(d.address); err != nil {
		return err
	}
	body, err := client.Data()
	if err != nil {
		return err
	}
	message := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\n"+
		"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n"+
		"Code Studysen : %s\r\nValable %d secondes.\r\n\r\n"+
		"Ou confirme la connexion dans l’application avec ce lien valable %d secondes :\r\n"+
		"%s/auth/email#challenge_id=%s&link_token=%s\r\n\r\n"+
		"Utilise uniquement le téléphone à l’origine de la demande. Si tu n’as rien demandé, ignore ce message.\r\n",
		sender, d.address, subject, d.otp, d.OTPSeconds, d.LinkSeconds, cfg.LinkOrigin, d.ID, d.link)
	if _, err = io.WriteString(body, message); err != nil {
		return err
	}
	// DATA attend l'acceptation du message. La connexion sera fermée même
	// si le relais refuse le message ou ne répond pas avant le délai.
	return body.Close()
}
