package cli_test

import (
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rest-sh/restish/v2/auth"
	authpkg "github.com/rest-sh/restish/v2/internal/auth"
)

func oauthTokenResponse(r *http.Request, accessToken string) *http.Response {
	return &http.Response{
		StatusCode: 200,
		Proto:      "HTTP/1.1",
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body: io.NopCloser(strings.NewReader(
			`{"access_token":"` + accessToken + `","token_type":"bearer","expires_in":3600}`,
		)),
		Request: r,
	}
}

// TestOAuthClientCredentials_BearerHeader verifies that an API configured with
// oauth-client-credentials adds the correct Authorization: Bearer header.
func TestOAuthClientCredentials_BearerHeader(t *testing.T) {
	var tokenCount atomic.Int32
	var rr requestRecorder
	c, _, _ := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://oauth.example.com/token":
			tokenCount.Add(1)
			return oauthTokenResponse(r, "cc-token"), nil
		case "https://api.example.com/items":
			rr.capture(r)
			return jsonResponse(200, `{}`), nil
		default:
			return &http.Response{
				StatusCode: 404,
				Proto:      "HTTP/1.1",
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader("not found")),
				Request:    r,
			}, nil
		}
	})

	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "oauth-client-credentials",
							"params": {
								"client_id": "myid",
								"client_secret": "mysecret",
								"token_url": "https://oauth.example.com/token"
							}
						}
					}
				}
			}
		}
	}`
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c.Hooks().TokenCachePath = filepath.Join(t.TempDir(), "tokens.json")

	if err := c.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := rr.Last().Header.Get("Authorization"); got != "Bearer cc-token" {
		t.Errorf("Authorization: got %q, want %q", got, "Bearer cc-token")
	}
}

func TestOAuthClientCredentials_RelativeTokenURLUsesProfileBase(t *testing.T) {
	var rr requestRecorder
	var tokenURL string
	c, _, _ := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://staging.example.com/api/oauth2/token":
			tokenURL = r.URL.String()
			return oauthTokenResponse(r, "relative-token"), nil
		case "https://staging.example.com/api/items":
			rr.capture(r)
			return jsonResponse(200, `{}`), nil
		default:
			return jsonResponse(404, `{"error":"not found"}`), nil
		}
	})

	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com/v1",
				"profiles": {
					"default": {
						"base_url": "https://staging.example.com/api",
						"auth": {
							"type": "oauth-client-credentials",
							"params": {
								"client_id": "myid",
								"client_secret": "mysecret",
								"token_url": "oauth2/token"
							}
						}
					}
				}
			}
		}
	}`
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c.Hooks().TokenCachePath = filepath.Join(t.TempDir(), "tokens.json")

	if err := c.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tokenURL != "https://staging.example.com/api/oauth2/token" {
		t.Fatalf("token URL = %q", tokenURL)
	}
	if got := rr.Last().Header.Get("Authorization"); got != "Bearer relative-token" {
		t.Fatalf("Authorization = %q", got)
	}
}

func TestOAuthClientCredentials_EnvSecretSource(t *testing.T) {
	t.Setenv("RESTISH_TEST_CLIENT_SECRET", "resolved-secret")
	var gotSecret string
	c, _, _ := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://oauth.example.com/token":
			body, _ := io.ReadAll(r.Body)
			values, _ := url.ParseQuery(string(body))
			gotSecret = values.Get("client_secret")
			return oauthTokenResponse(r, "env-token"), nil
		case "https://api.example.com/items":
			return jsonResponse(200, `{}`), nil
		default:
			return jsonResponse(404, `{}`), nil
		}
	})

	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "oauth-client-credentials",
							"params": {
								"client_id": "myid",
								"client_secret": "env:RESTISH_TEST_CLIENT_SECRET",
								"token_url": "https://oauth.example.com/token"
							}
						}
					}
				}
			}
		}
	}`
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c.Hooks().TokenCachePath = filepath.Join(t.TempDir(), "tokens.json")

	if err := c.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotSecret != "resolved-secret" {
		t.Fatalf("client_secret = %q, want resolved secret", gotSecret)
	}

	show, out, _ := newTestCLI(t)
	show.Hooks().ConfigPath = c.Hooks().ConfigPath
	if err := show.Run([]string{"restish", "api", "inspect", "myapi"}); err != nil {
		t.Fatalf("api inspect: %v", err)
	}
	if strings.Contains(out.String(), "resolved-secret") {
		t.Fatalf("api inspect leaked resolved secret: %s", out.String())
	}
}

// TestOAuthClientCredentials_TokenCached verifies that repeated requests reuse
// the cached token (token endpoint called only once).
func TestOAuthClientCredentials_TokenCached(t *testing.T) {
	var tokenCount atomic.Int32
	transport := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://oauth.example.com/token":
			tokenCount.Add(1)
			return oauthTokenResponse(r, "cached-cc-token"), nil
		case "https://api.example.com/items":
			return jsonResponse(200, `{}`), nil
		default:
			return &http.Response{
				StatusCode: 404,
				Proto:      "HTTP/1.1",
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader("not found")),
				Request:    r,
			}, nil
		}
	})

	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "oauth-client-credentials",
							"params": {
								"client_id": "myid",
								"client_secret": "mysecret",
								"token_url": "https://oauth.example.com/token"
							}
						}
					}
				}
			}
		}
	}`

	cacheFile := filepath.Join(t.TempDir(), "tokens.json")

	// First request.
	c1, _, _ := newTestCLI(t)
	c1.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c1.Hooks().TokenCachePath = cacheFile
	useTransport(c1, transport)
	if err := c1.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("first request: %v", err)
	}

	// Second request (new CLI instance, same cache file).
	c2, _, _ := newTestCLI(t)
	c2.Hooks().ConfigPath = c1.Hooks().ConfigPath
	c2.Hooks().TokenCachePath = cacheFile
	useTransport(c2, transport)
	if err := c2.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("second request: %v", err)
	}

	if n := tokenCount.Load(); n != 1 {
		t.Errorf("expected token endpoint called once across two requests, got %d", n)
	}
}

func TestSharedAuthProfileTokenCachedAcrossAPIs(t *testing.T) {
	var tokenCount atomic.Int32
	var first, second requestRecorder
	transport := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://oauth.example.com/token":
			tokenCount.Add(1)
			return oauthTokenResponse(r, "shared-token"), nil
		case "https://api.example.com/items":
			first.capture(r)
			return jsonResponse(200, `{}`), nil
		case "https://other.example.com/items":
			second.capture(r)
			return jsonResponse(200, `{}`), nil
		default:
			return jsonResponse(404, `{}`), nil
		}
	})

	cfg := `{
		"auth_profiles": {
			"shared": {
				"type": "oauth-client-credentials",
				"params": {
					"client_id": "myid",
					"client_secret": "mysecret",
					"token_url": "https://oauth.example.com/token"
				}
			}
		},
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {"default": {"auth_ref": "shared"}}
			},
			"other": {
				"base_url": "https://other.example.com",
				"profiles": {"default": {"auth_ref": "shared"}}
			}
		}
	}`

	cacheFile := filepath.Join(t.TempDir(), "tokens.json")
	c1, _, _ := newTestCLI(t)
	c1.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c1.Hooks().TokenCachePath = cacheFile
	useTransport(c1, transport)
	if err := c1.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("first request: %v", err)
	}

	c2, _, _ := newTestCLI(t)
	c2.Hooks().ConfigPath = c1.Hooks().ConfigPath
	c2.Hooks().TokenCachePath = cacheFile
	useTransport(c2, transport)
	if err := c2.Run([]string{"restish", "get", "other/items"}); err != nil {
		t.Fatalf("second request: %v", err)
	}

	if n := tokenCount.Load(); n != 1 {
		t.Fatalf("expected one shared token fetch, got %d", n)
	}
	if got := first.Last().Header.Get("Authorization"); got != "Bearer shared-token" {
		t.Fatalf("first Authorization = %q", got)
	}
	if got := second.Last().Header.Get("Authorization"); got != "Bearer shared-token" {
		t.Fatalf("second Authorization = %q", got)
	}
}

// TestOAuthClientCredentials_OIDCDiscovery verifies that setting issuer_url
// causes the CLI to discover the token endpoint via OIDC discovery.
func TestOAuthClientCredentials_OIDCDiscovery(t *testing.T) {
	var tokenCount atomic.Int32
	var rr requestRecorder
	c, _, _ := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://issuer.example.com/.well-known/openid-configuration":
			return &http.Response{
				StatusCode: 200,
				Proto:      "HTTP/1.1",
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"token_endpoint":"https://issuer.example.com/token"}`)),
				Request:    r,
			}, nil
		case "https://issuer.example.com/token":
			tokenCount.Add(1)
			return oauthTokenResponse(r, "oidc-cc-token"), nil
		case "https://api.example.com/items":
			rr.capture(r)
			return jsonResponse(200, `{}`), nil
		default:
			return &http.Response{
				StatusCode: 404,
				Proto:      "HTTP/1.1",
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader("not found")),
				Request:    r,
			}, nil
		}
	})

	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "oauth-client-credentials",
							"params": {
								"client_id": "myid",
								"client_secret": "mysecret",
								"issuer_url": "https://issuer.example.com"
							}
						}
					}
				}
			}
		}
	}`
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c.Hooks().TokenCachePath = filepath.Join(t.TempDir(), "tokens.json")

	if err := c.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := rr.Last().Header.Get("Authorization"); got != "Bearer oidc-cc-token" {
		t.Errorf("Authorization: got %q, want %q", got, "Bearer oidc-cc-token")
	}
}

// TestOAuthExpiredToken_RefetchesToken verifies that an expired cached token
// causes the handler to re-fetch a new one from the token endpoint.
func TestOAuthExpiredToken_RefetchesToken(t *testing.T) {
	var tokenCount atomic.Int32
	var rr requestRecorder
	c, _, _ := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://oauth.example.com/token":
			tokenCount.Add(1)
			return oauthTokenResponse(r, "new-token"), nil
		case "https://api.example.com/items":
			rr.capture(r)
			return jsonResponse(200, `{}`), nil
		default:
			return &http.Response{
				StatusCode: 404,
				Proto:      "HTTP/1.1",
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader("not found")),
				Request:    r,
			}, nil
		}
	})

	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "oauth-client-credentials",
							"params": {
								"client_id": "myid",
								"client_secret": "mysecret",
								"token_url": "https://oauth.example.com/token"
							}
						}
					}
				}
			}
		}
	}`

	cacheFile := filepath.Join(t.TempDir(), "tokens.json")

	// Pre-populate cache with expired token.
	tc := auth.NewTokenCache(cacheFile)
	_ = tc.Set("myapi:default", auth.CachedToken{
		AccessToken: "old-expired-token",
		Expiry:      time.Now().Add(-time.Hour),
	})

	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c.Hooks().TokenCachePath = cacheFile

	if err := c.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := rr.Last().Header.Get("Authorization"); got != "Bearer new-token" {
		t.Errorf("Authorization: got %q, want %q", got, "Bearer new-token")
	}
	if n := tokenCount.Load(); n != 1 {
		t.Errorf("expected token endpoint called once, got %d", n)
	}
}

// TestAuthLogout_RemovesEntry verifies that "api auth logout <name>"
// deletes the cached token for the named API.
func TestAuthLogout_RemovesEntry(t *testing.T) {
	cacheFile := filepath.Join(t.TempDir(), "tokens.json")
	tc := auth.NewTokenCache(cacheFile)
	_ = tc.Set("myapi:default", auth.CachedToken{AccessToken: "tok"})

	cfg := `{"apis": {"myapi": {"base_url": "https://api.example.com"}}}`
	c, out, _ := newTestCLI(t)
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c.Hooks().TokenCachePath = cacheFile

	if err := c.Run([]string{"restish", "api", "auth", "logout", "myapi"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out.String(), `profile "default"`) {
		t.Fatalf("expected current profile in output, got %q", out.String())
	}

	// Read through TokenCache so the test follows the on-disk CBOR format.
	got, err := auth.NewTokenCache(cacheFile).Get("myapi:default")
	if err != nil {
		t.Fatalf("reading cache: %v", err)
	}
	if got != nil {
		t.Error("expected cache entry to be deleted, but it still exists")
	}
}

func TestAuthLogout_AllProfiles(t *testing.T) {
	cacheFile := filepath.Join(t.TempDir(), "tokens.json")
	tc := auth.NewTokenCache(cacheFile)
	_ = tc.Set("myapi:default", auth.CachedToken{AccessToken: "tok1"})
	_ = tc.Set("myapi:prod", auth.CachedToken{AccessToken: "tok2"})
	_ = tc.Set("other:default", auth.CachedToken{AccessToken: "tok3"})

	cfg := `{"apis": {"myapi": {"base_url": "https://api.example.com"}}}`
	c, out, _ := newTestCLI(t)
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c.Hooks().TokenCachePath = cacheFile

	if err := c.Run([]string{"restish", "api", "auth", "logout", "--all-profiles", "myapi"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out.String(), "all profiles") {
		t.Fatalf("expected all profiles output, got %q", out.String())
	}
	cache := auth.NewTokenCache(cacheFile)
	other, err := cache.Get("other:default")
	if err != nil {
		t.Fatalf("reading unrelated cache entry: %v", err)
	}
	if other == nil {
		t.Fatal("expected unrelated cache entry to remain")
	}
	for _, key := range []string{"myapi:default", "myapi:prod"} {
		got, err := cache.Get(key)
		if err != nil {
			t.Fatalf("reading %q: %v", key, err)
		}
		if got != nil {
			t.Fatalf("expected %q to be deleted", key)
		}
	}
}

func TestAuthLogout_SharedAuthProfile(t *testing.T) {
	var tokenCount atomic.Int32
	transport := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://oauth.example.com/token":
			tokenCount.Add(1)
			return oauthTokenResponse(r, "shared-token"), nil
		case "https://api.example.com/items":
			return jsonResponse(200, `{}`), nil
		default:
			return jsonResponse(404, `{}`), nil
		}
	})
	cfg := `{
		"auth_profiles": {
			"shared": {
				"type": "oauth-client-credentials",
				"params": {
					"client_id": "myid",
					"client_secret": "mysecret",
					"token_url": "https://oauth.example.com/token"
				}
			}
		},
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {"default": {"auth_ref": "shared"}}
			}
		}
	}`
	cacheFile := filepath.Join(t.TempDir(), "tokens.json")
	cfgPath := writeAPIConfig(t, cfg)

	for _, args := range [][]string{
		{"restish", "get", "myapi/items"},
		{"restish", "api", "auth", "logout", "myapi"},
		{"restish", "get", "myapi/items"},
		{"restish", "api", "auth", "logout", "--auth-profile", "shared"},
		{"restish", "get", "myapi/items"},
	} {
		c, _, _ := newTestCLI(t)
		c.Hooks().ConfigPath = cfgPath
		c.Hooks().TokenCachePath = cacheFile
		useTransport(c, transport)
		if err := c.Run(args); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if n := tokenCount.Load(); n != 3 {
		t.Fatalf("token endpoint called %d times, want 3 after two clears", n)
	}
}

// TestAuthLogout_UnknownAPI verifies that clearing the cache for an
// unregistered API returns an error.
func TestAuthLogout_UnknownAPI(t *testing.T) {
	cfg := `{"apis": {}}`
	c, _, _ := newTestCLI(t)
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c.Hooks().TokenCachePath = filepath.Join(t.TempDir(), "tokens.json")

	if err := c.Run([]string{"restish", "api", "auth", "logout", "noapi"}); err == nil {
		t.Fatal("expected error for unknown API, got nil")
	}
}

func TestOAuthAuthorizationCode_NoBrowserManualCodeFallback(t *testing.T) {
	var rr requestRecorder
	c, _, errBuf := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://oauth.example.com/token":
			if err := r.ParseForm(); err != nil {
				t.Fatalf("ParseForm: %v", err)
			}
			if got := r.FormValue("code"); got != "manual-code" {
				t.Fatalf("code = %q", got)
			}
			return oauthTokenResponse(r, "manual-token"), nil
		case "https://api.example.com/items":
			rr.capture(r)
			return jsonResponse(200, `{}`), nil
		default:
			return jsonResponse(404, `{"error":"not found"}`), nil
		}
	})

	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "oauth-authorization-code",
							"params": {
								"client_id": "myid",
								"authorize_url": "https://oauth.example.com/authorize",
								"token_url": "https://oauth.example.com/token"
							}
						}
					}
				}
			}
		}
	}`
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c.Hooks().TokenCachePath = filepath.Join(t.TempDir(), "tokens.json")
	c.Hooks().PassReader = strings.NewReader("manual-code\n")

	if err := c.Run([]string{"restish", "--rsh-no-browser", "get", "myapi/items"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := rr.Last().Header.Get("Authorization"); got != "Bearer manual-token" {
		t.Fatalf("Authorization = %q", got)
	}
	if !strings.Contains(errBuf.String(), "Paste the authorization code") {
		t.Fatalf("expected manual code prompt, got %q", errBuf.String())
	}
}

func TestOAuthAuthorizationCode_RelativeEndpointsUseBaseURL(t *testing.T) {
	var rr requestRecorder
	var tokenRedirectURI string
	c, _, errBuf := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://api.example.com/v1/oauth2/token":
			if err := r.ParseForm(); err != nil {
				t.Fatalf("ParseForm: %v", err)
			}
			tokenRedirectURI = r.FormValue("redirect_uri")
			return oauthTokenResponse(r, "relative-auth-code-token"), nil
		case "https://api.example.com/v1/items":
			rr.capture(r)
			return jsonResponse(200, `{}`), nil
		default:
			return jsonResponse(404, `{"error":"not found"}`), nil
		}
	})

	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com/v1",
				"profiles": {
					"default": {
						"auth": {
							"type": "oauth-authorization-code",
							"params": {
								"client_id": "myid",
								"authorize_url": "oauth2/authorize",
								"token_url": "oauth2/token"
							}
						}
					}
				}
			}
		}
	}`
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c.Hooks().TokenCachePath = filepath.Join(t.TempDir(), "tokens.json")
	c.Hooks().PassReader = strings.NewReader("manual-code\n")

	if err := c.Run([]string{"restish", "--rsh-no-browser", "get", "myapi/items"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(errBuf.String(), "https://api.example.com/v1/oauth2/authorize?") {
		t.Fatalf("expected resolved authorize URL, got %q", errBuf.String())
	}
	if tokenRedirectURI != "http://localhost:8484/" {
		t.Fatalf("redirect_uri = %q", tokenRedirectURI)
	}
	if got := rr.Last().Header.Get("Authorization"); got != "Bearer relative-auth-code-token" {
		t.Fatalf("Authorization = %q", got)
	}
}

func TestOAuthDeviceCodeFlow(t *testing.T) {
	var rr requestRecorder
	c, _, errBuf := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://oauth.example.com/device":
			return &http.Response{
				StatusCode: 200,
				Proto:      "HTTP/1.1",
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{
					"device_code":"device-123",
					"user_code":"ABCD-EFGH",
					"verification_uri":"https://verify.example.com",
					"verification_uri_complete":"https://verify.example.com/complete",
					"interval":1,
					"expires_in":60
				}`)),
				Request: r,
			}, nil
		case "https://oauth.example.com/token":
			return oauthTokenResponse(r, "device-token"), nil
		case "https://api.example.com/items":
			rr.capture(r)
			return jsonResponse(200, `{}`), nil
		default:
			return jsonResponse(404, `{"error":"not found"}`), nil
		}
	})

	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "oauth-device-code",
							"params": {
								"client_id": "myid",
								"device_authorization_url": "https://oauth.example.com/device",
								"token_url": "https://oauth.example.com/token"
							}
						}
					}
				}
			}
		}
	}`
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c.Hooks().TokenCachePath = filepath.Join(t.TempDir(), "tokens.json")

	if err := c.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := rr.Last().Header.Get("Authorization"); got != "Bearer device-token" {
		t.Fatalf("Authorization = %q", got)
	}
	if !strings.Contains(errBuf.String(), "verify.example.com") {
		t.Fatalf("expected verification instructions on stderr, got %q", errBuf.String())
	}
}

func TestOAuthDeviceCode_RelativeEndpointsUseBaseURL(t *testing.T) {
	var rr requestRecorder
	var deviceURL string
	var tokenURL string
	c, _, errBuf := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://api.example.com/v1/oauth2/device":
			deviceURL = r.URL.String()
			return &http.Response{
				StatusCode: 200,
				Proto:      "HTTP/1.1",
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{
					"device_code":"device-123",
					"user_code":"ABCD-EFGH",
					"verification_uri":"https://verify.example.com",
					"interval":1,
					"expires_in":60
				}`)),
				Request: r,
			}, nil
		case "https://api.example.com/v1/oauth2/token":
			tokenURL = r.URL.String()
			return oauthTokenResponse(r, "relative-device-token"), nil
		case "https://api.example.com/v1/items":
			rr.capture(r)
			return jsonResponse(200, `{}`), nil
		default:
			return jsonResponse(404, `{"error":"not found"}`), nil
		}
	})

	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com/v1",
				"profiles": {
					"default": {
						"auth": {
							"type": "oauth-device-code",
							"params": {
								"client_id": "myid",
								"device_authorization_url": "oauth2/device",
								"token_url": "oauth2/token"
							}
						}
					}
				}
			}
		}
	}`
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c.Hooks().TokenCachePath = filepath.Join(t.TempDir(), "tokens.json")

	if err := c.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if deviceURL != "https://api.example.com/v1/oauth2/device" {
		t.Fatalf("device URL = %q", deviceURL)
	}
	if tokenURL != "https://api.example.com/v1/oauth2/token" {
		t.Fatalf("token URL = %q", tokenURL)
	}
	if got := rr.Last().Header.Get("Authorization"); got != "Bearer relative-device-token" {
		t.Fatalf("Authorization = %q", got)
	}
	if !strings.Contains(errBuf.String(), "verify.example.com") {
		t.Fatalf("expected verification instructions on stderr, got %q", errBuf.String())
	}
}

func TestOAuthClientCredentials_401RetryForcesFreshToken(t *testing.T) {
	var tokenCount atomic.Int32
	var apiCount atomic.Int32
	var rr requestRecorder
	c, _, _ := newTestCLI(t)
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://oauth.example.com/token":
			if tokenCount.Add(1) == 1 {
				return oauthTokenResponse(r, "stale-token"), nil
			}
			return oauthTokenResponse(r, "fresh-token"), nil
		case "https://api.example.com/items":
			rr.capture(r)
			if apiCount.Add(1) == 1 {
				return &http.Response{
					StatusCode: 401,
					Proto:      "HTTP/1.1",
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"error":"expired"}`)),
					Request:    r,
				}, nil
			}
			return jsonResponse(200, `{}`), nil
		default:
			return jsonResponse(404, `{"error":"not found"}`), nil
		}
	})

	cfg := `{
		"apis": {
			"myapi": {
				"base_url": "https://api.example.com",
				"profiles": {
					"default": {
						"auth": {
							"type": "oauth-client-credentials",
							"params": {
								"client_id": "myid",
								"client_secret": "mysecret",
								"token_url": "https://oauth.example.com/token"
							}
						}
					}
				}
			}
		}
	}`
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c.Hooks().TokenCachePath = filepath.Join(t.TempDir(), "tokens.json")

	if err := c.Run([]string{"restish", "get", "myapi/items"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tokenCount.Load() != 2 {
		t.Fatalf("expected token endpoint called twice, got %d", tokenCount.Load())
	}
	if apiCount.Load() != 2 {
		t.Fatalf("expected API called twice, got %d", apiCount.Load())
	}
	if got := rr.Last().Header.Get("Authorization"); got != "Bearer fresh-token" {
		t.Fatalf("Authorization = %q", got)
	}
}

func TestOAuthClientCredentials_UsesCachedTokenWithMissingEnvSecret(t *testing.T) {
	c, _, _ := newTestCLI(t)
	cacheKey := "myapi:default"
	c.Hooks().TokenCachePath = filepath.Join(t.TempDir(), "tokens.json")
	if err := auth.NewTokenCache(c.Hooks().TokenCachePath).Set(cacheKey, auth.CachedToken{
		AccessToken: "cached-token",
		Expiry:      time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("seed token cache: %v", err)
	}
	var tokenHits atomic.Int32
	var rr requestRecorder
	useTransport(c, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "oauth.example.com" {
			tokenHits.Add(1)
			return oauthTokenResponse(r, "fresh-token"), nil
		}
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
							"type": "oauth-client-credentials",
							"params": {
								"client_id": "myid",
								"client_secret": "env:MISSING_CLIENT_SECRET",
								"token_url": "https://oauth.example.com/token"
							}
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
	if tokenHits.Load() != 0 {
		t.Fatalf("token endpoint hits = %d, want 0", tokenHits.Load())
	}
	if got := rr.Last().Header.Get("Authorization"); got != "Bearer cached-token" {
		t.Fatalf("Authorization = %q, want cached token", got)
	}
}

// TestAuthLogout_RemovesExternalToolCachedHeaders checks that logout also
// drops the headers an external-tool helper cached with cachettl, which are
// stored under the profile's key with a per-command, per-host suffix.
func TestAuthLogout_RemovesExternalToolCachedHeaders(t *testing.T) {
	cacheFile := filepath.Join(t.TempDir(), "tokens.json")
	tc := auth.NewTokenCache(cacheFile)
	cached := "myapi:default" + authpkg.ExternalToolCacheInfix + "0123456789abcdef"
	other := "myapi:staging" + authpkg.ExternalToolCacheInfix + "0123456789abcdef"
	for _, key := range []string{cached, other} {
		if err := tc.Set(key, auth.CachedToken{AccessToken: `{"Authorization":["Bearer cached"]}`}); err != nil {
			t.Fatal(err)
		}
	}

	cfg := `{"apis": {"myapi": {"base_url": "https://api.example.com", "profiles": {"default": {"auth": {"type": "external-tool", "params": {"commandline": "./sign", "cachettl": "10m"}}}}}}}`
	c, _, _ := newTestCLI(t)
	c.Hooks().ConfigPath = writeAPIConfig(t, cfg)
	c.Hooks().TokenCachePath = cacheFile

	if err := c.Run([]string{"restish", "api", "auth", "logout", "myapi"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got, _ := auth.NewTokenCache(cacheFile).Get(cached); got != nil {
		t.Error("cached external-tool headers survived logout")
	}
	if got, _ := auth.NewTokenCache(cacheFile).Get(other); got == nil {
		t.Error("logout removed another profile's cached headers")
	}
}
