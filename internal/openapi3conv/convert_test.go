package openapi3conv_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/require"

	"go-backend/internal/openapi3conv"
)

func convertReal(t *testing.T) (*openapi3.T, []byte) {
	t.Helper()

	in, err := os.ReadFile("../../docs/swagger.json")
	require.NoError(t, err)

	out, err := openapi3conv.Convert(in)
	require.NoError(t, err)

	doc, err := openapi3.NewLoader().LoadFromData(out)
	require.NoError(t, err)

	return doc, out
}

func operation(t *testing.T, doc *openapi3.T, opID string) *openapi3.Operation {
	t.Helper()

	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			if op.OperationID == opID {
				return op
			}
		}
	}

	require.Failf(t, "operation not found", "%s", opID)

	return nil
}

func TestConvert_RealSpecIsValidOpenAPI3(t *testing.T) {
	doc, _ := convertReal(t)
	require.NoError(t, doc.Validate(context.Background()))
	require.True(t, strings.HasPrefix(doc.OpenAPI, "3.0"), doc.OpenAPI)
}

func TestConvert_KeepsAllOperations(t *testing.T) {
	in, err := os.ReadFile("../../docs/swagger.json")
	require.NoError(t, err)

	var raw struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
		} `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(in, &raw))

	want := map[string]struct{}{}
	for _, methods := range raw.Paths {
		for _, op := range methods {
			want[op.OperationID] = struct{}{}
		}
	}

	doc, _ := convertReal(t)
	got := map[string]struct{}{}
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			got[op.OperationID] = struct{}{}
		}
	}

	require.Len(t, got, 32)
	require.Equal(t, want, got)
}

func TestConvert_IgnoresWebSocketOperation(t *testing.T) {
	doc, _ := convertReal(t)
	require.Equal(t, true, operation(t, doc, "product-list-events").Extensions["x-cli-ignore"])
}

func TestConvert_ProtectedOperationsRequireApiKey(t *testing.T) {
	doc, _ := convertReal(t)

	op := operation(t, doc, "product-list-get")
	require.NotNil(t, op.Security)
	require.Len(t, *op.Security, 1)
	require.Contains(t, (*op.Security)[0], "ApiKeyAuth")

	scheme := doc.Components.SecuritySchemes["ApiKeyAuth"].Value
	require.Equal(t, "apiKey", scheme.Type)
	require.Equal(t, "header", scheme.In)
	require.Equal(t, "Auth", scheme.Name)
}

func TestConvert_PublicOperationsHaveNoSecurity(t *testing.T) {
	doc, _ := convertReal(t)
	require.Empty(t, doc.Security)

	for _, id := range []string{"auth-login", "auth-refresh", "user-register"} {
		op := operation(t, doc, id)
		require.True(t, op.Security == nil || len(*op.Security) == 0, id)
	}
}

func TestConvert_ServerIsBasePath(t *testing.T) {
	doc, _ := convertReal(t)
	require.NotEmpty(t, doc.Servers)
	require.Equal(t, "/api/v1", doc.Servers[0].URL)
}

func TestConvert_IsDeterministic(t *testing.T) {
	_, first := convertReal(t)
	_, second := convertReal(t)
	require.Equal(t, first, second)
}

func TestConvert_OperationWithoutResponses_Fails(t *testing.T) {
	in := `{"swagger":"2.0","info":{"title":"t","version":"1"},"basePath":"/api/v1",
"paths":{"/x":{"get":{"operationId":"x-get","responses":{}}}}}`

	_, err := openapi3conv.Convert([]byte(in))
	require.Error(t, err)
	require.True(t, errors.Is(err, openapi3conv.ErrNoResponses))
	require.Contains(t, err.Error(), "x-get")
}

func TestConvert_NoWildcardMediaTypes(t *testing.T) {
	doc, _ := convertReal(t)

	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if op.RequestBody != nil && op.RequestBody.Value != nil {
				require.NotContains(t, op.RequestBody.Value.Content, "*/*", "%s %s request", method, path)
			}

			if op.Responses == nil {
				continue
			}

			for code, resp := range op.Responses.Map() {
				if resp.Value != nil {
					require.NotContains(t, resp.Value.Content, "*/*", "%s %s response %s", method, path, code)
				}
			}
		}
	}
}
