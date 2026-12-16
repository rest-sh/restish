package cli_test

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rest-sh/restish/v2/internal/cli"
)

// TestBasicAuthHeader verifies that an http-basic profile sends the correct
// Authorization: Basic header on every request.
func TestBasicAuthHeader(t *testing.T) {
	var rr requestRecorder
	c, _, _ := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		rr.capture(r)
		return jsonResponse(200, `{}`), nil
	})

	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "http-basic",
							"params": {"username": "alice", "password": "s3cr3t"}
						}
					}
				}
			}
		}
	}`
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)

	if err := c.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got := rr.Last().Header.Get("Authorization")
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:s3cr3t"))
	if got != want {
		t.Errorf("Authorization header: got %q, want %q", got, want)
	}
}

func TestSilentMissingEnvAuthSuppressesError(t *testing.T) {
	t.Setenv("MISSING_RESTISH_TOKEN", "")
	c, out, errOut := newTestCLI(t)
	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "bearer",
							"params": {"token": "env:MISSING_RESTISH_TOKEN"}
						}
					}
				}
			}
		}
	}`
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)

	err := c.Run([]string{"restish", "get", "myapi/items", "--rsh-silent"})
	if exitCode(err) != 1 {
		t.Fatalf("exit code = %v, want 1 (err=%v)", exitCode(err), err)
	}
	if out.Len() != 0 || errOut.Len() != 0 {
		t.Fatalf("silent missing env auth wrote stdout=%q stderr=%q", out.String(), errOut.String())
	}
}

// TestBasicAuthPasswordPrompt verifies that when password is absent from params
// a prompt is written to stderr and the password is read from stdin.
func TestBasicAuthPasswordPrompt(t *testing.T) {
	var rr requestRecorder
	c, _, errBuf := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		rr.capture(r)
		return jsonResponse(200, `{}`), nil
	})

	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "http-basic",
							"params": {"username": "bob"}
						}
					}
				}
			}
		}
	}`
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	// Provide the password via PassReader (keeps Stdin free for body reads).
	c.Hooks().PassReader = strings.NewReader("hunter2\n")

	if err := c.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// The prompt should have been written to stderr.
	if !strings.Contains(errBuf.String(), "Password") {
		t.Errorf("expected password prompt on stderr, got: %q", errBuf.String())
	}

	got := rr.Last().Header.Get("Authorization")
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("bob:hunter2"))
	if got != want {
		t.Errorf("Authorization header: got %q, want %q", got, want)
	}
}

func TestAPIKeyAuthHeader(t *testing.T) {
	var rr requestRecorder
	c, _, _ := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		rr.capture(r)
		return jsonResponse(200, `{}`), nil
	})

	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "api-key",
							"params": {"in": "header", "name": "X-API-Key", "value": "secret-key"}
						}
					}
				}
			}
		}
	}`
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)

	if err := c.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := rr.Last().Header.Get("X-API-Key"); got != "secret-key" {
		t.Errorf("X-API-Key: got %q, want secret-key", got)
	}
}

func TestAPIKeyAuthQuery(t *testing.T) {
	var rr requestRecorder
	c, _, _ := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		rr.capture(r)
		return jsonResponse(200, `{}`), nil
	})

	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "api-key",
							"params": {"in": "query", "name": "api_key", "value": "secret-key"}
						}
					}
				}
			}
		}
	}`
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)

	if err := c.Run([]string{"restish", "get", "myapi/items?page=1"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	query := rr.Last().URL.Query()
	if got := query.Get("api_key"); got != "secret-key" {
		t.Errorf("api_key: got %q, want secret-key", got)
	}
	if got := query.Get("page"); got != "1" {
		t.Errorf("page: got %q, want 1", got)
	}
}

func TestAPIKeyAuthVerboseRedactsSecret(t *testing.T) {
	c, _, errBuf := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: 200,
			Proto:      "HTTP/1.1",
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       http.NoBody,
			Request:    r,
		}, nil
	})

	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "api-key",
							"params": {"in": "header", "name": "X-API-Key", "value": "secret-key"}
						}
					}
				}
			}
		}
	}`
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)

	if err := c.Run([]string{"restish", "get", "-v", "myapi/items"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	stderr := errBuf.String()
	if strings.Contains(stderr, "secret-key") {
		t.Fatalf("verbose output leaked API key:\n%s", stderr)
	}
	if !strings.Contains(stderr, "> X-Api-Key: <redacted>") {
		t.Fatalf("expected redacted API key header, got:\n%s", stderr)
	}
}

func TestAPIAuthGetProfileAuth(t *testing.T) {
	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "http-basic",
							"params": {"username": "carol", "password": "pass123"}
						}
					}
				}
			}
		}
	}`
	c, out, _ := newTestCLI(t)
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)

	if err := c.Run([]string{"restish", "api", "auth", "get", "myapi"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("carol:pass123"))
	got := strings.TrimSpace(out.String())
	if got != want {
		t.Errorf("auth get output: got %q, want %q", got, want)
	}
}

func TestAuthHeaderCommandRemoved(t *testing.T) {
	cfg := `{"apis": {}}`
	c, _, _ := newTestCLI(t)
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)

	err := c.Run([]string{"restish", "auth-header", "noapi"})
	if err == nil {
		t.Fatal("expected top-level auth-header to be removed")
	}
	if strings.Contains(err.Error(), "unknown API") {
		t.Fatalf("auth-header command still appears registered: %v", err)
	}
}

func TestUnknownAuthTypeListsSupportedValues(t *testing.T) {
	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "mystery"
						}
					}
				}
			}
		}
	}`
	c, _, _ := newTestCLI(t)
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)

	err := c.Run([]string{"restish", "get", "myapi/items"})
	if err == nil {
		t.Fatal("expected unknown auth type error")
	}
	for _, want := range []string{"api-key", "http-basic", "oauth-client-credentials", "oauth-authorization-code", "oauth-device-code", "external-tool"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("expected supported auth type %q in error, got %v", want, err)
		}
	}
}

func TestExternalToolAuthPromptsAndStoresApproval(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell command test not supported on Windows")
	}
	var rr requestRecorder
	commandLine := `echo '{"headers":{"Authorization":["Bearer tool-token"]}}'`
	cfg := fmt.Sprintf(`{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "external-tool",
							"params": {"commandline": %q}
						}
					}
				}
			}
		}
	}`, commandLine)

	configDir := t.TempDir()
	configPath := filepath.Join(configDir, "restish.json")
	if err := os.WriteFile(configPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	c, _, errBuf := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		rr.capture(r)
		return jsonResponse(200, `{}`), nil
	})
	c.Hooks().ConfigPath = configPath
	c.Hooks().PassReader = strings.NewReader("y\n")
	if err := c.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if got := rr.Last().Header.Get("Authorization"); got != "Bearer tool-token" {
		t.Fatalf("Authorization = %q", got)
	}
	if !strings.Contains(errBuf.String(), "Approve external auth tool") {
		t.Fatalf("expected approval prompt, got %q", errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(configDir, "external-tool-approvals.json")); err != nil {
		t.Fatalf("expected approval cache: %v", err)
	}

	c2, _, errBuf2 := newTestCLI(t)
	useTransport(c2, func(r *http.Request) (*http.Response, error) {
		return jsonResponse(200, `{}`), nil
	})
	c2.Hooks().ConfigPath = configPath
	c2.Hooks().PassReader = strings.NewReader("")
	if err := c2.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("second run should reuse approval: %v", err)
	}
	if strings.Contains(errBuf2.String(), "Approve external auth tool") {
		t.Fatalf("did not expect second approval prompt, got %q", errBuf2.String())
	}
}

func TestExternalToolAuthChangedCommandRequiresNewApproval(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell command test not supported on Windows")
	}
	configDir := t.TempDir()
	configPath := filepath.Join(configDir, "restish.json")
	writeConfig := func(commandLine string) {
		t.Helper()
		cfg := fmt.Sprintf(`{
			"apis": {
				"myapi": {
					"base_url": "https://api.example.com",
					"profiles": {
						"default": {
							"auth": {
								"type": "external-tool",
								"params": {"commandline": %q}
							}
						}
					}
				}
			}
		}`, commandLine)
		if err := os.WriteFile(configPath, []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	writeConfig(`echo '{"headers":{"Authorization":["Bearer one"]}}'`)
	c, _, _ := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		return jsonResponse(200, `{}`), nil
	})
	c.Hooks().ConfigPath = configPath
	c.Hooks().PassReader = strings.NewReader("y\n")
	if err := c.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("first run: %v", err)
	}

	writeConfig(`echo '{"headers":{"Authorization":["Bearer two"]}}'`)
	c2, _, _ := newTestCLI(t)
	useTransport(c2, func(r *http.Request) (*http.Response, error) {
		return jsonResponse(200, `{}`), nil
	})
	c2.Hooks().ConfigPath = configPath
	c2.Hooks().PassReader = strings.NewReader("n\n")
	err := c2.Run([]string{"restish", "get", "myapi/items"})
	if err == nil {
		t.Fatal("expected changed command to require approval")
	}
	if !strings.Contains(err.Error(), "not approved") {
		t.Fatalf("expected approval error, got %v", err)
	}
}

func TestExternalToolAuthRejectsUnapprovedCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell command test not supported on Windows")
	}
	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "external-tool",
							"params": {"commandline": "true"}
						}
					}
				}
			}
		}
	}`
	c, _, _ := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		return jsonResponse(200, `{}`), nil
	})
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c.Hooks().PassReader = strings.NewReader("n\n")
	err := c.Run([]string{"restish", "get", "myapi/items"})
	if err == nil {
		t.Fatal("expected unapproved command error")
	}
	if !strings.Contains(err.Error(), "not approved") {
		t.Fatalf("expected approval error, got %v", err)
	}
}

func TestAPIAuthApproveRecordsExternalToolApproval(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell command test not supported on Windows")
	}
	const commandLine = `echo '{"headers":{"Authorization":["Bearer tool-token"]}}'`
	configPath := writeAPIConfig(t, fmt.Sprintf(`{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {"type": "external-tool", "params": {"commandline": %q}},
						"credentials": {
							"Partner": {"auth": {"type": "external-tool", "params": {"commandline": "true"}}},
							"Key": {"auth": {"type": "http-basic", "params": {"username": "u", "password": "p"}}}
						}
					},
					"plain": {}
				}
			}
		}
	}`, commandLine))
	run := func(stdin string, args ...string) (string, error) {
		t.Helper()
		c, out, _ := newTestCLI(t)
		useTransport(c, func(r *http.Request) (*http.Response, error) {
			if got := r.Header.Get("Authorization"); got != "Bearer tool-token" {
				t.Errorf("Authorization = %q", got)
			}
			return jsonResponse(200, `{}`), nil
		})
		c.Hooks().ConfigPath = configPath
		c.Hooks().PassReader = strings.NewReader(stdin)
		err := c.Run(append([]string{"restish"}, args...))
		return out.String(), err
	}

	// Declining the prompt points at the non-interactive approval command.
	_, err := run("", "get", "myapi/items")
	if err == nil || !strings.Contains(err.Error(), `running: restish api auth approve myapi`) {
		t.Fatalf("expected approve hint, got %v", err)
	}

	out, err := run("", "api", "auth", "approve", "myapi")
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	for _, want := range []string{
		"Approved external auth tool for myapi/default (profile auth):\n  " + commandLine + "\nCommand SHA-256: sha256:",
		"Approved external auth tool for myapi/default (credential Partner):\n  true\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in output, got:\n%s", want, out)
		}
	}
	if strings.Contains(out, "credential Key") {
		t.Fatalf("non external-tool credential listed:\n%s", out)
	}

	// The approved command now runs with no prompt answer available.
	if _, err := run("", "get", "myapi/items"); err != nil {
		t.Fatalf("request after approve: %v", err)
	}
	out, err = run("", "api", "auth", "approve", "myapi")
	if err != nil || strings.Count(out, "Already approved external auth tool") != 2 {
		t.Fatalf("expected idempotent approve, err=%v out:\n%s", err, out)
	}

	_, err = run("", "api", "auth", "approve", "myapi", "--rsh-profile", "plain")
	if err == nil || !strings.Contains(err.Error(), "no external-tool auth to approve") {
		t.Fatalf("expected no external-tool error, got %v", err)
	}
}

func TestPromotedAPIAuthApprove(t *testing.T) {
	tests := map[string]struct {
		surface cli.CommandSurface
		args    []string
	}{
		"root support commands": {cli.CommandSurface{PromotedAPI: "myapi"}, []string{"auth", "approve"}},
		"namespace":             {cli.CommandSurface{PromotedAPI: "myapi", SupportCommandNamespace: "cli"}, []string{"cli", "auth", "approve"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			c, out, _ := newTestCLI(t)
			c.SetCommandSurface(tt.surface)
			useTransport(c, func(r *http.Request) (*http.Response, error) {
				return jsonResponse(200, minimalOpenAPI), nil
			})
			c.Hooks().ConfigPath = writeAPIConfig(t, `{
				"apis": {
					"myapi": {
						"base_url": "https://api.example.com",
						"profiles": {
							"default": {"auth": {"type": "external-tool", "params": {"commandline": "true"}}}
						}
					}
				}
			}`)
			err := c.Run(append([]string{"restish"}, tt.args...))
			if err != nil || !strings.Contains(out.String(), "Approved external auth tool for myapi/default (profile auth):\n  true\n") {
				t.Fatalf("approve: err=%v out:\n%s", err, out.String())
			}
		})
	}
}

func TestAPIAuthApproveRejectsDynamicCommandSources(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	t.Setenv("SIGNER_COMMAND", "sign --token super-secret")
	for name, commandLine := range map[string]string{
		"command": "command:touch " + marker,
		"env":     "env:SIGNER_COMMAND",
	} {
		t.Run(name, func(t *testing.T) {
			c, out, errOut := newTestCLI(t)
			c.Hooks().ConfigPath = writeAPIConfig(t, fmt.Sprintf(`{
				"apis": {"myapi": {"base_url": "https://api.example.com", "profiles": {"default": {
					"auth": {"type": "external-tool", "params": {"commandline": %q}}
				}}}}
			}`, commandLine))
			err := c.Run([]string{"restish", "api", "auth", "approve", "myapi"})
			if err == nil || !strings.Contains(err.Error(), "cannot be approved without a prompt") {
				t.Fatalf("expected dynamic source error, got %v", err)
			}
			if _, statErr := os.Stat(marker); statErr == nil {
				t.Fatal("approve ran the command: source")
			}
			if all := out.String() + errOut.String() + err.Error(); strings.Contains(all, "super-secret") {
				t.Fatalf("approve exposed the env value: %s", all)
			}
			if _, statErr := os.Stat(filepath.Join(filepath.Dir(c.Hooks().ConfigPath), "external-tool-approvals.json")); statErr == nil {
				t.Fatal("approve recorded an approval for a dynamic source")
			}
		})
	}
}

func TestExternalToolApproveHintKeepsConfigFlag(t *testing.T) {
	configPath := writeAPIConfig(t, `{
		"apis": {"myapi": {"base_url": "https://api.example.com", "profiles": {"stage one": {
			"auth": {"type": "external-tool", "params": {"commandline": "true"}}
		}}}}
	}`)
	run := func(args ...string) error {
		t.Helper()
		c, _, _ := newTestCLI(t)
		c.Hooks().ConfigPath = ""
		useTransport(c, func(r *http.Request) (*http.Response, error) {
			return jsonResponse(200, `{}`), nil
		})
		return c.Run(append([]string{"restish", "--rsh-config", configPath}, args...))
	}

	err := run("--rsh-profile", "stage one", "get", "myapi/items")
	want := "running: restish --rsh-config " + configPath + " api auth approve myapi --rsh-profile 'stage one'"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("expected %q in error, got %v", want, err)
	}
	// The hinted command works as printed, and the request then succeeds.
	if err := run("api", "auth", "approve", "myapi", "--rsh-profile", "stage one"); err != nil {
		t.Fatalf("hinted command failed: %v", err)
	}
	if err := run("--rsh-profile", "stage one", "get", "myapi/items"); err != nil {
		t.Fatalf("request after approve: %v", err)
	}
}
