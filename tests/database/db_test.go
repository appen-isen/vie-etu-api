// Tests black-box : package externe, seule l'API publique de database est testee.
package database_test

import (
	"context"
	"testing"
	"time"

	"appen/vie-etu-api/internal/database"
)

func TestNewPool_MalformedURL(t *testing.T) {
	_, err := database.NewPool(context.Background(), "ceci-n-est-pas-une-url")
	if err == nil {
		t.Fatal("NewPool: erreur attendue pour une URL mal formee")
	}
}

func TestNewPool_UnreachableHost(t *testing.T) {
	// port 1 : connexion refusee instantanement, pas besoin de vraie base
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := database.NewPool(ctx, "postgres://u:p@127.0.0.1:1/db?sslmode=disable")
	if err == nil {
		t.Fatal("NewPool: erreur attendue pour un hote injoignable")
	}
}
