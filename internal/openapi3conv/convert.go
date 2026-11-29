// Package openapi3conv converts the swag-generated Swagger 2.0 document into OpenAPI 3.
package openapi3conv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi2conv"
	"github.com/getkin/kin-openapi/openapi3"
)

// ErrNoResponses is returned when an operation declares no responses.
var ErrNoResponses = errors.New("operation has no responses")

const (
	webSocketOperationID = "product-list-events"
	cliIgnoreExtension   = "x-cli-ignore"
)

// Convert turns a Swagger 2.0 JSON document into a validated, deterministic OpenAPI 3 JSON document.
func Convert(swagger2 []byte) ([]byte, error) {
	var v2 openapi2.T
	if err := json.Unmarshal(swagger2, &v2); err != nil {
		return nil, fmt.Errorf("parse swagger 2 document: %w", err)
	}

	for path, item := range v2.Paths {
		for method, op := range item.Operations() {
			if op.Responses == nil || op.Responses.Len() == 0 {
				return nil, fmt.Errorf("%w: %s (%s %s)", ErrNoResponses, op.OperationID, method, path)
			}
		}
	}

	doc, err := openapi2conv.ToV3(&v2)
	if err != nil {
		return nil, fmt.Errorf("convert to openapi 3: %w", err)
	}

	if v2.BasePath != "" {
		doc.Servers = openapi3.Servers{{
			URL:         v2.BasePath,
			Description: "",
			Variables:   nil,
			Extensions:  nil,
		}}
	}

	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			if op.OperationID == webSocketOperationID {
				if op.Extensions == nil {
					op.Extensions = map[string]any{}
				}

				op.Extensions[cliIgnoreExtension] = true
			}
		}
	}

	if err := doc.Validate(context.Background()); err != nil {
		return nil, fmt.Errorf("validate openapi 3 document: %w", err)
	}

	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal openapi 3 document: %w", err)
	}

	return append(out, '\n'), nil
}
