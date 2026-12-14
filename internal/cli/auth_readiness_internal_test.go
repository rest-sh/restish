package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rest-sh/restish/v2/internal/spec"
)

func TestOperationSecurityIssuesCapsListedOperations(t *testing.T) {
	undeclared := []spec.CredentialAlternative{{{ID: "BearerAuth", Undeclared: true}}}
	var ops []spec.Operation
	for i := range maxSecurityIssueOperations + 3 {
		ops = append(ops, spec.Operation{
			Method:                 "get",
			Path:                   fmt.Sprintf("/items/%02d", i),
			CredentialAlternatives: undeclared,
		})
	}

	issues := operationSecurityIssues(ops)
	if len(issues) != 1 {
		t.Fatalf("got %d issues, want 1: %q", len(issues), issues)
	}
	issue := issues[0]
	if got := strings.Count(issue, "\n    - GET /items/"); got != maxSecurityIssueOperations {
		t.Errorf("listed %d operations, want %d:\n%s", got, maxSecurityIssueOperations, issue)
	}
	for _, want := range []string{"(13 operations)", "    - GET /items/00", "    ... and 3 more\n  action: "} {
		if !strings.Contains(issue, want) {
			t.Errorf("missing %q in:\n%s", want, issue)
		}
	}
}
