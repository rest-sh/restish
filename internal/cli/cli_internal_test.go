package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/rest-sh/restish/v2/config"
)

func TestExplicitConfigSidecarAndCachePaths(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "restish.json")
	c := &CLI{
		Paths:              config.NewPathsWithConfigFile(cfgPath),
		explicitConfigFile: true,
	}
	if got, want := c.tokenCachePath(), filepath.Join(filepath.Dir(cfgPath), "tokens.cbor"); got != want {
		t.Fatalf("tokenCachePath() = %q, want %q", got, want)
	}
	if got, want := c.externalToolApprovalsPath(), filepath.Join(filepath.Dir(cfgPath), "external-tool-approvals.json"); got != want {
		t.Fatalf("externalToolApprovalsPath() = %q, want %q", got, want)
	}
	if got := c.specCacheDir(); !strings.Contains(got, filepath.Join("specs", "configs")) {
		t.Fatalf("specCacheDir() = %q, want config-scoped specs dir", got)
	}
	if got := c.cacheDir(); !strings.Contains(got, "configs") {
		t.Fatalf("cacheDir() = %q, want config-scoped cache dir", got)
	}
}

func TestRecordExternalToolApprovalsKeepsConcurrentApprovals(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "restish.json")
	c := &CLI{hooks: testHooks{ConfigPath: cfgPath}}

	hashes := []string{"sha256:a", "sha256:b", "sha256:c", "sha256:d", "sha256:e", "sha256:f", "sha256:g", "sha256:h"}
	var wg sync.WaitGroup
	for _, hash := range hashes {
		wg.Add(1)
		go func(hash string) {
			defer wg.Done()
			if err := c.recordExternalToolApprovals(hash); err != nil {
				t.Errorf("recordExternalToolApprovals: %v", err)
			}
		}(hash)
	}
	wg.Wait()

	data, err := os.ReadFile(c.externalToolApprovalsPath())
	if err != nil {
		t.Fatalf("read approvals: %v", err)
	}
	var stored externalToolApprovals
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatalf("approvals file is not valid JSON: %v\n%s", err, data)
	}
	if !reflect.DeepEqual(stored.Approved, hashes) {
		t.Fatalf("concurrent approvals lost: got %#v, want %#v", stored.Approved, hashes)
	}
	matches, err := filepath.Glob(c.externalToolApprovalsPath() + ".*.tmp")
	if err != nil {
		t.Fatalf("glob temp files: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("expected temp files to be cleaned up, got %v", matches)
	}
}

func TestExternalToolApproveCommandFollowsCommandSurface(t *testing.T) {
	tests := []struct {
		name    string
		surface CommandSurface
		api     string
		profile string
		want    string
	}{
		{name: "default surface", api: "demo", profile: "default", want: "restish api auth approve demo"},
		{name: "profile", api: "demo", profile: "stage one", want: "restish api auth approve demo --rsh-profile 'stage one'"},
		{name: "promoted", surface: CommandSurface{PromotedAPI: "demo"}, api: "demo", want: "restish auth approve"},
		{name: "namespace", surface: CommandSurface{PromotedAPI: "demo", SupportCommandNamespace: "cli"}, api: "demo", profile: "stage", want: "restish cli auth approve --rsh-profile stage"},
		{name: "hidden support commands", surface: CommandSurface{PromotedAPI: "demo", HideSupportCommands: true}, api: "demo", want: ""},
		{name: "other API on promoted surface", surface: CommandSurface{PromotedAPI: "demo"}, api: "other", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := New()
			if tt.surface.PromotedAPI != "" {
				c.SetCommandSurface(tt.surface)
			}
			if got := c.externalToolApproveCommand(tt.api, tt.profile); got != tt.want {
				t.Fatalf("externalToolApproveCommand() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestIsSignalCancellationRequiresSignalCause(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(errors.New("ordinary cancellation"))
	if isSignalCancellation(context.Canceled, ctx) {
		t.Fatal("ordinary context cancellation should not map to signal exit")
	}

	sigCtx, signalCancel := context.WithCancelCause(context.Background())
	signalCancel(signalCancelError{signal: os.Interrupt})
	if !isSignalCancellation(context.Canceled, sigCtx) {
		t.Fatal("signal cancellation should map to signal exit")
	}
}

func TestRootContextUsesSignalHandlingByDefault(t *testing.T) {
	c := New()
	called := false
	c.hooks.SignalAwareContext = func() (context.Context, context.CancelFunc) {
		called = true
		return context.WithCancel(context.Background())
	}

	_, cancel := c.rootContext()
	cancel()

	if !called {
		t.Fatal("default CLI should install signal-aware context")
	}
}

func TestSetSignalHandlingFalseUsesPlainContext(t *testing.T) {
	c := New()
	c.SetSignalHandling(false)
	c.hooks.SignalAwareContext = func() (context.Context, context.CancelFunc) {
		t.Fatal("signal-aware context should not be installed when signal handling is disabled")
		return context.WithCancel(context.Background())
	}

	ctx, cancel := c.rootContext()
	cancel()

	if isSignalCancellation(context.Canceled, ctx) {
		t.Fatal("plain cancellation should not map to signal exit")
	}
}

func TestUsageErrorExitsTwo(t *testing.T) {
	c := New()
	c.hooks.ConfigPath = filepath.Join(t.TempDir(), "restish.json")

	err := c.Run([]string{"restish", "get"})
	var exitErr *ExitCodeError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected ExitCodeError, got %T: %v", err, err)
	}
	if exitErr.Code != 2 {
		t.Fatalf("exit code = %d, want 2", exitErr.Code)
	}
}

func TestSignalCancellationExits130FromRun(t *testing.T) {
	c := New()
	c.hooks.ConfigPath = filepath.Join(t.TempDir(), "restish.json")
	c.hooks.SignalAwareContext = func() (context.Context, context.CancelFunc) {
		ctx, cancelCause := context.WithCancelCause(context.Background())
		cancelCause(signalCancelError{signal: os.Interrupt})
		return ctx, func() {}
	}
	c.hooks.HTTPTransport = roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, context.Canceled
	})

	err := c.Run([]string{"restish", "get", "https://api.example.com/items"})
	var exitErr *ExitCodeError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected ExitCodeError, got %T: %v", err, err)
	}
	if exitErr.Code != 130 {
		t.Fatalf("exit code = %d, want 130", exitErr.Code)
	}
}

func TestGeneratedAPINames_FastPath(t *testing.T) {
	cfg := &config.Config{
		APIs: map[string]*config.APIConfig{
			"myapi":    {BaseURL: "https://api.example.com"},
			"otherapi": {BaseURL: "https://other.example.com"},
		},
	}
	c := &CLI{}

	// Plain API name as first arg → only that API is loaded.
	got := c.generatedAPINames([]string{"restish", "myapi", "list-items"}, cfg)
	if !reflect.DeepEqual(got, []string{"myapi"}) {
		t.Errorf("got %v, want [myapi]", got)
	}
}

func TestGeneratedAPINames_SkipsLeadingFlags(t *testing.T) {
	cfg := &config.Config{
		APIs: map[string]*config.APIConfig{
			"myapi": {BaseURL: "https://api.example.com"},
		},
	}
	c := &CLI{}

	// Boolean short flag before API name: -v myapi op
	got := c.generatedAPINames([]string{"restish", "-v", "myapi", "op"}, cfg)
	if !reflect.DeepEqual(got, []string{"myapi"}) {
		t.Errorf("-v flag: got %v, want [myapi]", got)
	}

	// Value flag with = form: --rsh-profile=default myapi op
	got = c.generatedAPINames([]string{"restish", "--rsh-profile=default", "myapi", "op"}, cfg)
	if !reflect.DeepEqual(got, []string{"myapi"}) {
		t.Errorf("--flag=value: got %v, want [myapi]", got)
	}

	// Value flag with separate value: --rsh-profile default myapi op
	got = c.generatedAPINames([]string{"restish", "--rsh-profile", "default", "myapi", "op"}, cfg)
	if !reflect.DeepEqual(got, []string{"myapi"}) {
		t.Errorf("--flag value: got %v, want [myapi]", got)
	}

	got = c.generatedAPINames([]string{"restish", "--rsh-insecure", "myapi", "op"}, cfg)
	if !reflect.DeepEqual(got, []string{"myapi"}) {
		t.Errorf("--bool flag: got %v, want [myapi]", got)
	}

	got = c.generatedAPINames([]string{"restish", "-vv", "myapi", "op"}, cfg)
	if !reflect.DeepEqual(got, []string{"myapi"}) {
		t.Errorf("count flag cluster: got %v, want [myapi]", got)
	}
}

func TestGeneratedAPINames_BuiltinVerb(t *testing.T) {
	cfg := &config.Config{
		APIs: map[string]*config.APIConfig{
			"myapi":    {BaseURL: "https://api.example.com"},
			"otherapi": {BaseURL: "https://other.example.com"},
		},
	}
	c := &CLI{}

	// Built-in verb first → no generated APIs are needed.
	got := c.generatedAPINames([]string{"restish", "get", "myapi/items"}, cfg)
	if len(got) != 0 {
		t.Errorf("builtin verb: got %v, want none", got)
	}
}

func TestGeneratedAPINames_UnknownArg(t *testing.T) {
	cfg := &config.Config{
		APIs: map[string]*config.APIConfig{
			"myapi": {BaseURL: "https://api.example.com"},
		},
	}
	c := &CLI{}

	// First positional is not a configured API → no generated API is needed.
	got := c.generatedAPINames([]string{"restish", "unknown"}, cfg)
	if len(got) != 0 {
		t.Errorf("unknown arg: got %v, want none", got)
	}
}

func TestGeneratedAPINames_NoArgs(t *testing.T) {
	cfg := &config.Config{
		APIs: map[string]*config.APIConfig{
			"aaa": {BaseURL: "https://a.example.com"},
			"bbb": {BaseURL: "https://b.example.com"},
		},
	}
	c := &CLI{}

	// No args → load all, sorted.
	got := c.generatedAPINames([]string{"restish"}, cfg)
	want := []string{"aaa", "bbb"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("no args: got %v, want %v", got, want)
	}
}

func TestGeneratedAPINames_HelpAndCompletionLoadAll(t *testing.T) {
	cfg := &config.Config{
		APIs: map[string]*config.APIConfig{
			"aaa": {BaseURL: "https://a.example.com"},
			"bbb": {BaseURL: "https://b.example.com"},
		},
	}
	c := &CLI{}
	want := []string{"aaa", "bbb"}

	for _, args := range [][]string{
		{"restish", "--help"},
		{"restish", "help", "aaa"},
		{"restish", "__complete", "get", ""},
	} {
		got := c.generatedAPINames(args, cfg)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%v: got %v, want %v", args, got, want)
		}
	}
}

func TestGeneratedAPINames_CompletionLoadsOnlyMatchingAPIs(t *testing.T) {
	cfg := &config.Config{
		APIs: map[string]*config.APIConfig{
			"aaa":     {BaseURL: "https://a.example.com"},
			"aaa-ext": {BaseURL: "https://ae.example.com"},
			"bbb":     {BaseURL: "https://b.example.com"},
		},
	}
	c := &CLI{}
	all := []string{"aaa", "aaa-ext", "bbb"}

	for _, tc := range []struct {
		args []string
		want []string
	}{
		// operations of one API: that API (and the APIs it prefixes)
		{[]string{"restish", "__complete", "aaa", ""}, []string{"aaa", "aaa-ext"}},
		{[]string{"restish", "__completeNoDesc", "bbb", "list-"}, []string{"bbb"}},
		{[]string{"restish", "__complete", "-p", "prod", "bbb", ""}, []string{"bbb"}},
		{[]string{"restish", "__complete", "zzz", ""}, []string{}},
		// built-in commands: unchanged, everything. Completing the root word
		// itself loads no spec; see TestGeneratedAPINames_RootCompletionLoadsNoSpec.
		{[]string{"restish", "__complete", "get", ""}, all},
	} {
		got := c.generatedAPINames(tc.args, cfg)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%v: got %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestGeneratedAPINames_RootCompletionLoadsNoSpec(t *testing.T) {
	cfg := &config.Config{
		APIs: map[string]*config.APIConfig{
			"aaa": {BaseURL: "https://a.example.com"},
			"bbb": {BaseURL: "https://b.example.com"},
		},
	}
	c := &CLI{}
	for _, args := range [][]string{
		{"restish", "__complete", ""},
		{"restish", "__complete", "aa"},
		{"restish", "__completeNoDesc", ""},
		{"restish", "__complete", "-p", "prod", ""},
	} {
		if got := c.generatedAPINames(args, cfg); len(got) != 0 {
			t.Errorf("%v: got %v, want no API", args, got)
		}
	}
}

func TestGeneratedAPINames_TargetedAPIHelpLoadsOnlyThatAPI(t *testing.T) {
	cfg := &config.Config{
		APIs: map[string]*config.APIConfig{
			"aaa": {BaseURL: "https://a.example.com"},
			"bbb": {BaseURL: "https://b.example.com"},
		},
	}
	c := &CLI{}
	got := c.generatedAPINames([]string{"restish", "aaa", "list-items", "--help"}, cfg)
	if !reflect.DeepEqual(got, []string{"aaa"}) {
		t.Fatalf("targeted API help: got %v, want [aaa]", got)
	}
}

func TestQuietGeneratedWarningsForScan(t *testing.T) {
	cfg := &config.Config{
		APIs: map[string]*config.APIConfig{
			"myapi": {BaseURL: "https://api.example.com"},
		},
	}

	tests := []struct {
		name string
		args []string
		want bool
	}{
		{name: "root help", args: []string{"restish", "--help"}, want: true},
		{name: "builtin help", args: []string{"restish", "get", "--help"}, want: true},
		{name: "unknown help", args: []string{"restish", "github", "--help"}, want: true},
		{name: "api help", args: []string{"restish", "myapi", "--help"}, want: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := quietGeneratedWarningsForScan(scanCLIArgs(tc.args), cfg)
			if got != tc.want {
				t.Fatalf("quietGeneratedWarningsForScan(%v) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}

func TestScanVersionDoesNotRequestGeneratedAPICommandTree(t *testing.T) {
	cfg := &config.Config{
		APIs: map[string]*config.APIConfig{
			"myapi": {BaseURL: "https://api.example.com"},
		},
	}
	scan := scanCLIArgs([]string{"restish", "--version"})
	if !scan.Bootstrap {
		t.Fatal("--version should remain a bootstrap command")
	}
	if scan.GeneratedAPICommandTree {
		t.Fatal("--version should not load generated API command metadata")
	}
	if got := (&CLI{}).generatedAPINamesForScan(scan, cfg); len(got) != 0 {
		t.Fatalf("--version generated APIs = %v, want none", got)
	}

	helpScan := scanCLIArgs([]string{"restish", "--help"})
	if !helpScan.GeneratedAPICommandTree {
		t.Fatal("--help should still include generated API commands")
	}
	if got := (&CLI{}).generatedAPINamesForScan(helpScan, cfg); !reflect.DeepEqual(got, []string{"myapi"}) {
		t.Fatalf("--help generated APIs = %v, want [myapi]", got)
	}
}
