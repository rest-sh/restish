// Package scalar turns decoded values into plain text.
package scalar

import (
	"encoding/json"
	"fmt"
)

// String returns v as fmt.Sprint does, except that floats, also those inside
// maps and slices, are written as in JSON. JSON numbers are usually decoded
// into float64, and fmt.Sprint writes 1000000 as 1e+06, which is not what the
// server sent and breaks an ID or a URL made from it.
func String(v any) string {
	return fmt.Sprint(plainFloats(v))
}

func plainFloats(v any) any {
	switch value := v.(type) {
	case float32, float64:
		// NaN and infinities are not JSON; leave them to fmt.
		if text, err := json.Marshal(value); err == nil {
			return json.Number(text)
		}
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = plainFloats(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(value))
		for key, item := range value {
			out[key] = plainFloats(item)
		}
		return out
	case map[any]any:
		out := make(map[any]any, len(value))
		for key, item := range value {
			out[plainFloats(key)] = plainFloats(item)
		}
		return out
	}
	return v
}
