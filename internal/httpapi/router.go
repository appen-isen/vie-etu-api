package httpapi

import (
	"net/http"

	_ "appen/vie-etu-api/docs" // spec OpenAPI generee par swag (docs/)

	httpSwagger "github.com/swaggo/http-swagger"
)

// NewMux construit le routeur de l'API.
//
// La doc Swagger n'est montee qu'en dev : en prod elle exposerait la
// surface de l'API (endpoints, schemas) publiquement. Pour une doc
// accessible en staging, la proteger par authentification plutot que
// de la rendre publique.
func NewMux(db Pinger, env string) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", HealthHandler(db, env))
	if env == "dev" {
		mux.Handle("GET /swagger/", httpSwagger.WrapHandler)
	}
	return mux
}
