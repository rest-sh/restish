package cli

import (
	"reflect"
	"testing"

	openapiparam "github.com/rest-sh/restish/v2/internal/openapi"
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

func TestEditYAMLKeepsNumbersPlain(t *testing.T) {
	got, err := marshalEditValue("yaml", map[string]any{"id": float64(1000000)})
	if err != nil {
		t.Fatal(err)
	}
	if want := "id: 1000000\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
