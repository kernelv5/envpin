// Package apispec embeds the OpenAPI 3 document of the REST API (SPEC 7). The server
// serves it at /api/v1/openapi.yaml.
package apispec

import _ "embed"

// Spec is the OpenAPI 3.0.3 document (openapi.yaml), as shipped in the repository.
//
//go:embed openapi.yaml
var Spec []byte
