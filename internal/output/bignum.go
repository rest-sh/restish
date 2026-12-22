package output

import (
	"encoding/json"
	"math/big"
)

// Response bodies keep integers that do not fit int64/uint64 as json.Number
// (JSON decoding) or *big.Int (jq results). Neither YAML nor CBOR knows those
// types, so convert them into each encoder's native big-number form instead of
// letting them fall back to strings or structs.

func hasBigNumbers(v any) bool {
	switch value := v.(type) {
	case json.Number, *big.Int:
		return true
	case []any:
		for _, item := range value {
			if hasBigNumbers(item) {
				return true
			}
		}
	case map[string]any:
		for _, item := range value {
			if hasBigNumbers(item) {
				return true
			}
		}
	}
	return false
}

// mapBigNumbers returns a copy of v with every json.Number and *big.Int
// replaced by convert's result. The input is not modified.
func mapBigNumbers(v any, convert func(any) any) any {
	switch value := v.(type) {
	case json.Number, *big.Int:
		return convert(value)
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = mapBigNumbers(item, convert)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(value))
		for key, item := range value {
			out[key] = mapBigNumbers(item, convert)
		}
		return out
	}
	return v
}

// cborBigNumbers converts integer json.Number values to *big.Int so they are
// encoded as CBOR bignums (tags 2/3) rather than text strings.
func cborBigNumbers(v any) any {
	if !hasBigNumbers(v) {
		return v
	}
	return mapBigNumbers(v, func(n any) any {
		if num, ok := n.(json.Number); ok {
			if i, ok := new(big.Int).SetString(num.String(), 10); ok {
				return i
			}
		}
		return n
	})
}
