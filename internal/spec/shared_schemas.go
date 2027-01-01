package spec

import (
	"net/url"
	"strings"

	v3 "github.com/pb33f/libopenapi/datamodel/high/v3"
)

const (
	componentSchemaRefPrefix = "#/components/schemas/"
	bundledSchemaRefPrefix   = "#/$defs/"
)

// SharedSchemas holds JSON Schemas by their name in components.schemas. They
// are kept apart from the operations because large APIs refer to the same ones
// from many operations.
type SharedSchemas map[string]map[string]any

// BundleJSONSchema returns a copy of schema that is usable outside of its
// OpenAPI document: refs to component schemas point into $defs, which has every
// schema that is referred to directly or indirectly. Refs that are not in
// shared are left alone.
func BundleJSONSchema(schema map[string]any, shared SharedSchemas) map[string]any {
	if schema == nil {
		return nil
	}
	defs := map[string]any{}
	out := bundleSchemaValue(schema, shared, defs).(map[string]any)
	if len(defs) == 0 {
		return out
	}
	if own, ok := out["$defs"].(map[string]any); ok {
		for name, def := range own {
			if _, exists := defs[name]; !exists {
				defs[name] = def
			}
		}
	}
	out["$defs"] = defs
	return out
}

func bundleSchemaValue(value any, shared SharedSchemas, defs map[string]any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v)+1)
		for key, child := range v {
			out[key] = bundleSchemaValue(child, shared, defs)
		}
		ref, _ := v["$ref"].(string)
		name := componentSchemaName(ref)
		def, ok := shared[name]
		if !ok {
			return out
		}
		out["$ref"] = bundledSchemaRefPrefix + strings.TrimPrefix(ref, componentSchemaRefPrefix)
		if _, done := defs[name]; !done {
			defs[name] = nil // a recursive schema refers to itself
			defs[name] = bundleSchemaValue(def, shared, defs)
		}
		return out
	case map[any]any: // from the CBOR cache
		out := make(map[string]any, len(v))
		for key, child := range v {
			if name, ok := key.(string); ok {
				out[name] = child
			}
		}
		return bundleSchemaValue(out, shared, defs)
	case []any:
		out := make([]any, len(v))
		for i, child := range v {
			out[i] = bundleSchemaValue(child, shared, defs)
		}
		return out
	default:
		return value
	}
}

// componentSchemaName returns the name of the component schema that ref points
// to or into, or "" for any other ref.
func componentSchemaName(ref string) string {
	rest, ok := strings.CutPrefix(ref, componentSchemaRefPrefix)
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, "/")
	if unescaped, err := url.PathUnescape(name); err == nil {
		name = unescaped
	}
	return strings.NewReplacer("~1", "/", "~0", "~").Replace(name)
}

// collectSharedSchemas returns the component schemas that the parameters and
// request bodies of ops refer to, directly or indirectly.
func collectSharedSchemas(ops []Operation, components *v3.Components) SharedSchemas {
	if components == nil || components.Schemas == nil {
		return nil
	}
	shared := SharedSchemas{}
	for _, op := range ops {
		for _, param := range op.Parameters {
			shared.collect(param.JSONSchema, components)
		}
		if op.Help.Request != nil {
			shared.collect(op.Help.Request.JSONSchema, components)
		}
		for _, request := range op.Help.Requests {
			shared.collect(request.JSONSchema, components)
		}
	}
	return shared
}

func (s SharedSchemas) collect(value any, components *v3.Components) {
	switch v := value.(type) {
	case map[string]any:
		if ref, ok := v["$ref"].(string); ok {
			s.add(componentSchemaName(ref), components)
		}
		for _, child := range v {
			s.collect(child, components)
		}
	case []any:
		for _, child := range v {
			s.collect(child, components)
		}
	}
}

func (s SharedSchemas) add(name string, components *v3.Components) {
	proxy := components.Schemas.GetOrZero(name)
	if _, done := s[name]; done || proxy == nil {
		return
	}
	schema := map[string]any{"$ref": proxy.GetReference()}
	if !proxy.IsReference() {
		schema = schemaJSONMap(proxy.Schema())
	}
	if schema == nil {
		return
	}
	s[name] = schema
	s.collect(schema, components)
}

func setSharedSchemas(ops []Operation, shared SharedSchemas) {
	for i := range ops {
		ops[i].SharedSchemas = shared
	}
}
