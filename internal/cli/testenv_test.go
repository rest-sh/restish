package cli_test

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rest-sh/restish/v2/internal/spec"
)

// setupTestPlugins is set by the integration-tagged plugin tests.
var setupTestPlugins func(dir string)

// TestMain isolates the tests from the caller's environment and owns the
// temporary directory that holds the throwaway home directory and any helper
// plugin binaries.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "restish-cli-test-*")
	if err != nil {
		dir = ""
	} else {
		isolateTestEnvironment(dir)
	}
	if setupTestPlugins != nil {
		setupTestPlugins(dir)
	}

	code := m.Run()

	if dir != "" {
		_ = os.RemoveAll(dir)
	}
	os.Exit(code)
}

// isolateTestEnvironment makes the test binary independent of the machine it
// runs on: no Restish settings from the caller's environment, a throwaway home
// directory so nothing is read from or written to the real one, and no DNS
// lookups. Tests that need a specific value still set it with t.Setenv.
func isolateTestEnvironment(root string) {
	// The Go toolchain derives its caches from the home directory. Pin them
	// first so helper plugin builds keep using the real build and module caches.
	pinGoEnvironment()

	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "RSH_") {
			_ = os.Unsetenv(name)
		}
	}
	for _, name := range []string{"BROWSER", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		_ = os.Unsetenv(name)
	}

	home := filepath.Join(root, "home")
	_ = os.MkdirAll(home, 0o700)
	_ = os.Setenv("HOME", home)
	if runtime.GOOS == "windows" {
		_ = os.Setenv("USERPROFILE", home)
		_ = os.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
		_ = os.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	}

	// Spec discovery resolves hosts to decide whether they are public. Answer
	// with a public documentation address (RFC 5737) instead of asking DNS.
	spec.SetLookupIPAddrForTesting(func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.IPv4(192, 0, 2, 1)}}, nil
	})
}

func pinGoEnvironment() {
	names := []string{"GOCACHE", "GOMODCACHE", "GOPATH", "GOENV"}
	out, err := exec.Command("go", append([]string{"env"}, names...)...).Output()
	if err != nil {
		return
	}
	values := strings.Split(strings.TrimRight(string(out), "\r\n"), "\n")
	if len(values) != len(names) {
		return
	}
	for i, name := range names {
		if value := strings.TrimSpace(values[i]); value != "" {
			_ = os.Setenv(name, value)
		}
	}
}
