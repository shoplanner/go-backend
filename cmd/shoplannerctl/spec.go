package main

import _ "embed"

// spec is the OpenAPI 3 description of the shoplanner API, converted from docs/swagger.json by
// `task generate`. restish builds the generated commands from it.
//
//go:embed openapi3.gen.json
var spec []byte
