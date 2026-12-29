package httpapi_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/pb33f/libopenapi"
	validator "github.com/pb33f/libopenapi-validator"

	"appen/vie-etu-api/internal/httpapi"
)

func TestContract(t *testing.T) {
	spec, err := os.ReadFile("../../api/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := libopenapi.NewDocument(spec)
	if err != nil {
		t.Fatal(err)
	}
	v, errs := validator.NewValidator(doc)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if ok, problems := v.ValidateDocument(); !ok {
		t.Fatalf("OpenAPI: %v", problems)
	}

	// Les clients mobiles sont générés depuis ce contrat (voir le README) : un
	// motif contenant un caractère non ASCII brut, tel U+2028, donne
	// une expression régulière JavaScript invalide dans le code généré.
	t.Run("motifs en ASCII", func(t *testing.T) {
		var tree any
		if err := json.Unmarshal(spec, &tree); err != nil {
			t.Fatal(err)
		}
		var walk func(path string, node any)
		walk = func(path string, node any) {
			switch n := node.(type) {
			case map[string]any:
				for k, child := range n {
					if s, ok := child.(string); ok && k == "pattern" {
						if i := strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r > 0x7e }); i >= 0 {
							t.Errorf("%s/pattern : caractère %U brut, utiliser une classe comme \\s", path, []rune(s[i:])[0])
						}
					}
					walk(path+"/"+k, child)
				}
			case []any:
				for i, child := range n {
					walk(path+"/"+strconv.Itoa(i), child)
				}
			}
		}
		walk("#", tree)
	})

	for _, tc := range []struct {
		path, env string
		failure   error
		code      int
	}{
		{"/health", "dev", nil, 200},
		{"/health", "production", nil, 200},
		{"/health", "production", errors.New("indisponible"), 503},
		{"/live", "dev", nil, 200},
		{"/live", "production", errors.New("indisponible"), 200},
	} {
		t.Run(tc.env+tc.path+"/"+http.StatusText(tc.code), func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			httpapi.NewMux(stubPinger{tc.failure}, tc.env, nil).ServeHTTP(rec, req)
			if rec.Code != tc.code {
				t.Fatalf("code %d, attendu %d", rec.Code, tc.code)
			}
			resp := rec.Result()
			defer func() {
				if err := resp.Body.Close(); err != nil {
					t.Error(err)
				}
			}()
			if ok, problems := v.ValidateHttpRequestResponse(req, resp); !ok {
				t.Fatalf("contrat: %v", problems)
			}
		})
	}

	t.Run("réponse hors contrat", func(t *testing.T) {
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "application/json")
		rec.Header().Set("X-Request-ID", strings.Repeat("A", 26))
		rec.Body.WriteString(`{"status":"error","private":true}`)
		resp := rec.Result()
		defer func() {
			if err := resp.Body.Close(); err != nil {
				t.Error(err)
			}
		}()
		if ok, _ := v.ValidateHttpRequestResponse(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/live", nil), resp); ok {
			t.Fatal("la réponse hors schéma a été acceptée")
		}
	})

	for _, env := range []string{"dev", "production"} {
		mux := httpapi.NewMux(stubPinger{}, env, nil)
		for _, path := range []string{"/swagger/doc.json", "/swagger/index.html", "/swagger/swagger-ui-bundle.js"} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
			if env == "production" {
				if rec.Code != http.StatusNotFound {
					t.Fatalf("production %s: %d", path, rec.Code)
				}
				continue
			}
			if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
				t.Fatalf("dev %s: %d", path, rec.Code)
			}
			if path == "/swagger/doc.json" && rec.Body.String() != string(spec) {
				t.Fatal("document servi différent du contrat")
			}
			if path == "/swagger/index.html" && !strings.Contains(rec.Body.String(), "/swagger/doc.json") {
				t.Fatal("contrat absent de Swagger UI")
			}
		}
	}
}
