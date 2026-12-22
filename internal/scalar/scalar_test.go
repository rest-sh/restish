package scalar

import (
	"encoding/json"
	"math"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestString(t *testing.T) {
	for _, tt := range []struct {
		value any
		want  string
	}{
		{float64(1000000), "1000000"},
		{float64(-123456789012), "-123456789012"},
		{12345678.5, "12345678.5"},
		{0.00000123, "0.00000123"},
		{float32(16777216), "16777216"},
		{1e21, "1e+21"},
		{math.Inf(1), "+Inf"},
		{1000000, "1000000"},
		{json.Number("12345678901234567890"), "12345678901234567890"},
		{"1e+06", "1e+06"},
		{true, "true"},
		{nil, "<nil>"},
		{[]any{float64(1000000), "a"}, "[1000000 a]"},
		{map[string]any{"id": float64(1000000)}, "map[id:1000000]"},
		{map[any]any{2000000.5: 3000000.5}, "map[2000000.5:3000000.5]"},
	} {
		if got := String(tt.value); got != tt.want {
			t.Errorf("String(%#v) = %q, want %q", tt.value, got, tt.want)
		}
	}
}

func TestYAMLNumbers(t *testing.T) {
	value := map[string]any{
		"big":  json.Number("12345678901234567890"),
		"id":   float64(1000000),
		"inf":  math.Inf(1),
		"list": []any{12345678.5, "1e+06"},
		"map":  map[any]any{1: 2000000.5},
	}
	data, err := yaml.Marshal(YAMLNumbers(value))
	if err != nil {
		t.Fatal(err)
	}
	want := "big: 12345678901234567890\nid: 1000000\ninf: .inf\nlist:\n    - 12345678.5\n    - \"1e+06\"\nmap:\n    1: 2000000.5\n"
	if string(data) != want {
		t.Errorf("got %q, want %q", data, want)
	}
	if value["id"] != float64(1000000) {
		t.Error("the input was modified")
	}
}
