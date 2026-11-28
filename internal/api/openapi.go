package api

import (
	"net/http"

	apispec "github.com/kernelv5/envpin/api"
)

// The OpenAPI document is public: it describes the API and holds no data.
func init() {
	registerRoutes(func(a *API, mux *http.ServeMux) {
		mux.HandleFunc("GET /api/v1/openapi.yaml", serveOpenAPI)
	})
}

func serveOpenAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/yaml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(apispec.Spec)
}
