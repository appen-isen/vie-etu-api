// Package api embarque le contrat de référence de Studysen.
package api

import _ "embed"

// OpenAPI est le document servi tel quel en développement.
//
//go:embed openapi.json
var OpenAPI string
