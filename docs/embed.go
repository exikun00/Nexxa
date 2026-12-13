package docs

import _ "embed"

// OpenAPISpec contains the embedded OpenAPI 3.1.0 specification for Nexxa API v1.
//
//go:embed openapi.yaml
var OpenAPISpec []byte
