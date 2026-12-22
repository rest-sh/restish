package cli

import (
	"reflect"
	"testing"

	openapiparam "github.com/rest-sh/restish/v2/internal/openapi"
	"github.com/rest-sh/restish/v2/internal/spec"
)

func TestGeneratedObjectFieldsKeepNumbersPlain(t *testing.T) {
	got, err := generatedObjectFields([]string{"max: 12345678.5"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []openapiparam.Field{{Key: "max", Value: "12345678.5"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestGeneratedObjectFieldsKeepNumbersUnderIntegerKeysPlain(t *testing.T) {
	got, err := generatedObjectFields([]string{"1: 22345678.5"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []openapiparam.Field{{Key: "1", Value: "22345678.5"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestXCLIPromptKeepsNumbersPlain(t *testing.T) {
	prompt := spec.XCLIPromptVar{Default: 12345678.5, Enum: []any{12345678.5, 22345678.5}}
	if got, want := xcliPromptLabel("", "limit", prompt), "limit (12345678.5, 22345678.5) [12345678.5]: "; got != want {
		t.Errorf("label = %q, want %q", got, want)
	}
	for value, want := range map[string]string{"": "12345678.5", "22345678.5": "22345678.5"} {
		got, err := validateXCLIPromptValue("limit", value, prompt)
		if err != nil || got != want {
			t.Errorf("validateXCLIPromptValue(%q) = %q, %v, want %q", value, got, err, want)
		}
	}
}

func TestEditYAMLKeepsNumbersPlain(t *testing.T) {
	got, err := marshalEditValue("yaml", map[string]any{"id": float64(1000000)})
	if err != nil {
		t.Fatal(err)
	}
	if want := "id: 1000000\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
