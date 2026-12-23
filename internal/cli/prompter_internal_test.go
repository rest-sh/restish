package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPromptSourceClosesOpenedTTY(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tty")
	if err := os.WriteFile(path, []byte("y\n"), 0o600); err != nil {
		t.Fatalf("write tty fixture: %v", err)
	}

	oldOpenTTY := promptOpenTTY
	t.Cleanup(func() {
		promptOpenTTY = oldOpenTTY
	})
	promptOpenTTY = func() (*os.File, error) {
		return os.Open(path)
	}

	c := &CLI{
		Stdin:  io.NopCloser(strings.NewReader("")),
		Stdout: &bytes.Buffer{},
		Stderr: &bytes.Buffer{},
	}
	src, cleanup := c.promptSource()
	f, ok := src.(*os.File)
	if !ok {
		t.Fatalf("promptSource returned %T, want *os.File", src)
	}
	cleanup()
	if _, err := f.Stat(); err == nil {
		t.Fatal("expected cleanup to close opened prompt file")
	}
}

func TestVisiblePromptHookDoesNotEnableSecretPrompt(t *testing.T) {
	oldOpenTTY := promptOpenTTY
	t.Cleanup(func() { promptOpenTTY = oldOpenTTY })
	promptOpenTTY = func() (*os.File, error) { return nil, os.ErrNotExist }

	c := &CLI{Stdin: io.NopCloser(strings.NewReader(""))}
	c.hooks.PromptFunc = func(context.Context, string) (string, error) { return "", nil }
	if c.canPromptSecretInteractively() {
		t.Fatal("visible prompt hook unexpectedly enabled secret prompting")
	}
}

// TestConfirmEnterAtTerminal locks the default answer for a bare Enter at an
// interactive terminal: trust prompts ("[y/N]") decline, and only prompts
// that opt in to a yes default ("[Y/n]") accept.
func TestConfirmEnterAtTerminal(t *testing.T) {
	oldIsTerminal := promptIsTerminal
	t.Cleanup(func() { promptIsTerminal = oldIsTerminal })
	promptIsTerminal = func(io.Reader) bool { return true }

	newCLI := func(input string) *CLI {
		c := &CLI{Stdin: io.NopCloser(strings.NewReader("")), Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
		c.hooks.PassReader = strings.NewReader(input)
		return c
	}
	ctx := t.Context()

	for _, tc := range []struct {
		name  string
		input string
		want  bool
	}{
		{"enter declines", "\n", false},
		{"blank declines", "  \n", false},
		{"yes accepts", "yes\n", true},
		{"y accepts", "Y\n", true},
		{"no declines", "n\n", false},
	} {
		got, err := newCLI(tc.input).Confirm(ctx, "Trust this? [y/N] ")
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("Confirm %s: got %v, want %v", tc.name, got, tc.want)
		}
	}

	got, err := newCLI("\n").confirmDefault(ctx, "Continue? [Y/n] ", true)
	if err != nil {
		t.Fatal(err)
	}
	if !got {
		t.Error("confirmDefault(yes) should accept Enter at a terminal")
	}

	// The approval that guards running an external auth command must not be
	// recorded by a bare Enter.
	c := newCLI("\n")
	c.hooks.ConfigPath = filepath.Join(t.TempDir(), "restish.json")
	if err := c.ensureExternalToolApproved(ctx, "demo", "default", "./sign"); err == nil {
		t.Fatal("external-tool approval accepted a bare Enter")
	}
	if _, err := os.Stat(c.externalToolApprovalsPath()); err == nil {
		t.Fatal("approval was saved after a bare Enter")
	}
}
