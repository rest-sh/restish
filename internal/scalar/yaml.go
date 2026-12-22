package scalar

import (
	"encoding/json"
	"math"
	"math/big"
	"reflect"

	"go.yaml.in/yaml/v3"
)

// YAMLNumbers returns a copy of v in which big numbers and floats are plain
// (unquoted) YAML scalars, ready for yaml.Marshal.
// The YAML encoder would write the float 1000000 as 1e+06, which is not what
// the server sent and which YAML 1.1 parsers such as PyYAML read as a string.
func YAMLNumbers(v any) any {
	switch value := v.(type) {
	case float32, float64:
		if f := reflect.ValueOf(value).Float(); math.IsNaN(f) || math.IsInf(f, 0) {
			return v
		}
	case json.Number, *big.Int:
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = YAMLNumbers(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(value))
		for key, item := range value {
			out[key] = YAMLNumbers(item)
		}
		return out
	case map[any]any:
		out := make(map[any]any, len(value))
		for key, item := range value {
			out[key] = YAMLNumbers(item)
		}
		return out
	default:
		return v
	}
	// An empty tag lets the encoder resolve the scalar itself: numeric text is
	// emitted plain, with no quotes and no explicit !!int tag (which YAML 1.2
	// parsers would otherwise need for out-of-range ints).
	return &yaml.Node{Kind: yaml.ScalarNode, Value: String(v)}
}
