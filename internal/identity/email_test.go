package identity

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func TestPilotAddresses(t *testing.T) {
	domains := []string{"campus.example.test", "info.example.test"}
	for _, local := range []string{"Ari", "ari", "ari.test+2", "A_B-1", strings.Repeat("x", 64)} {
		got, err := normalizeEmail(local+"@CAMPUS.Example.Test", domains)
		if err != nil || got != local+"@campus.example.test" {
			t.Errorf("partie locale ou domaine altéré pour %q", local)
		}
	}
	for _, raw := range []string{"a@İnfo.example.test", "a@sub.campus.example.test", "a@campus.example.test.",
		"a@campus.example.test.invalid", "a@b@campus.example.test", "a..b@campus.example.test", "<a@campus.example.test>",
		"a\n@campus.example.test", "a@campus.example.test ", "a", strings.Repeat("x", 65) + "@campus.example.test"} {
		if _, err := normalizeEmail(raw, domains); !errors.Is(err, ErrEmailInput) {
			t.Errorf("adresse hors périmètre acceptée %q", raw)
		}
	}
}

func TestEmailProofBinding(t *testing.T) {
	const id = "dc640d8d-4c00-40bf-9b05-a94bb113653e"
	raw := bytes.Repeat([]byte{123}, 32)
	secret := base64.RawURLEncoding.EncodeToString(raw)
	digest := sha256.Sum256(raw)
	otp := "000042"
	p := EmailProof{ID: strings.ToUpper(id), ContextSecret: secret, OTP: &otp}
	challenge, binding, err := p.validate()
	if err != nil || challenge != id || !bytes.Equal(binding, digest[:]) {
		t.Fatal("OTP avec zéro initial ou contexte canonique refusé")
	}
	for _, bad := range []string{"42", "0000420", " 00042", "００００４２", "00004x"} {
		p.OTP = &bad
		if _, _, err := p.validate(); !errors.Is(err, ErrEmailInput) {
			t.Fatal("OTP non conforme accepté")
		}
	}
	confirmed := true
	p.OTP = nil
	p.LinkToken = &secret
	p.Confirmed = &confirmed
	p.ContextSecret = secret + "="
	if _, _, err := p.validate(); !errors.Is(err, ErrEmailInput) {
		t.Fatal("contexte avec remplissage accepté")
	}
}
