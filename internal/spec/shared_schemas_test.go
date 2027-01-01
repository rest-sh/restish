package spec

import (
	"reflect"
	"testing"
	"time"
)

const sharedSchemasSpec = `openapi: 3.0.3
info: {title: Shared, version: "1"}
paths:
  /nodes:
    post:
      operationId: addNode
      parameters:
        - name: colors
          in: query
          schema: {type: array, items: {$ref: '#/components/schemas/Color'}}
      requestBody:
        content:
          application/json:
            schema: {$ref: '#/components/schemas/Node'}
      responses:
        "200":
          description: OK
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Unused'}
components:
  schemas:
    Color: {type: string, enum: [red, blue]}
    Node:
      type: object
      properties:
        color: {$ref: '#/components/schemas/Color'}
        next: {$ref: '#/components/schemas/Node'}
    Unused: {type: object, properties: {id: {type: integer}}}
`

func TestBundleJSONSchemaFromOperations(t *testing.T) {
	apiSpec, err := OpenAPILoader{}.Load([]byte(sharedSchemasSpec))
	if err != nil {
		t.Fatal(err)
	}
	opts := OperationOptions{BaseURL: "https://example.com"}
	fresh, err := apiSpec.OperationSet(opts)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := StoreSpecInCache(dir, "demo", "v1", apiSpec, nil, opts, time.Hour); err != nil {
		t.Fatal(err)
	}
	cached, ok := LoadOperationSetFromCache(dir, "demo", "v1", nil, opts)
	if !ok {
		t.Fatal("operations are not cached")
	}

	color := map[string]any{"type": "string", "enum": []any{"red", "blue"}}
	node := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"color": map[string]any{"$ref": "#/$defs/Color"},
			"next":  map[string]any{"$ref": "#/$defs/Node"},
		},
	}
	wantBody := map[string]any{
		"type":       "object",
		"properties": node["properties"],
		"$defs":      map[string]any{"Color": color, "Node": node},
	}
	wantParam := map[string]any{
		"type":  "array",
		"items": map[string]any{"$ref": "#/$defs/Color"},
		"$defs": map[string]any{"Color": color},
	}
	for name, set := range map[string]OperationSet{"fresh": fresh, "cached": cached} {
		t.Run(name, func(t *testing.T) {
			op := set.Operations[0]
			if got := BundleJSONSchema(op.Help.Request.JSONSchema, op.SharedSchemas); !reflect.DeepEqual(got, wantBody) {
				t.Errorf("body schema = %#v, want %#v", got, wantBody)
			}
			if got := BundleJSONSchema(op.Parameters[0].JSONSchema, op.SharedSchemas); !reflect.DeepEqual(got, wantParam) {
				t.Errorf("parameter schema = %#v, want %#v", got, wantParam)
			}
			if _, ok := op.SharedSchemas["Unused"]; ok {
				t.Error("SharedSchemas has a schema that only a response uses")
			}
		})
	}
}

func TestBundleJSONSchemaRefs(t *testing.T) {
	shared := SharedSchemas{
		"Item":     {"properties": map[string]any{"id": map[string]any{"type": "integer"}}},
		"List«A»":  {"type": "array"},
		"Alias":    {"$ref": "#/components/schemas/Item"},
		"Unneeded": {"type": "null"},
	}
	tests := []struct {
		name, ref, want string
		defs            []string
	}{
		{"into a schema", "#/components/schemas/Item/properties/id", "#/$defs/Item/properties/id", []string{"Item"}},
		{"escaped name", "#/components/schemas/List%C2%ABA%C2%BB", "#/$defs/List%C2%ABA%C2%BB", []string{"List«A»"}},
		{"alias", "#/components/schemas/Alias", "#/$defs/Alias", []string{"Alias", "Item"}},
		{"missing", "#/components/schemas/Missing", "#/components/schemas/Missing", nil},
		{"other location", "other.yaml#/Item", "other.yaml#/Item", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := map[string]any{"items": map[string]any{"$ref": tt.ref}}
			got := BundleJSONSchema(in, shared)
			if ref := got["items"].(map[string]any)["$ref"]; ref != tt.want {
				t.Errorf("$ref = %q, want %q", ref, tt.want)
			}
			defs, _ := got["$defs"].(map[string]any)
			if len(defs) != len(tt.defs) {
				t.Errorf("$defs = %#v, want %q", defs, tt.defs)
			}
			for _, name := range tt.defs {
				if defs[name] == nil {
					t.Errorf("$defs has no %q", name)
				}
			}
			if in["items"].(map[string]any)["$ref"] != tt.ref || in["$defs"] != nil {
				t.Errorf("input was changed: %#v", in)
			}
		})
	}
}
