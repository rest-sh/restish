package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/rest-sh/restish/v2/config"
	"github.com/rest-sh/restish/v2/internal/fileutil"
	"github.com/spf13/cobra"
)

type externalToolApprovals struct {
	Approved []string `json:"approved"`
}

func (c *CLI) ensureExternalToolApproved(ctx context.Context, apiName, profileName, commandLine string) error {
	if commandLine == "" {
		return nil
	}
	hash := externalToolCommandHash(commandLine)
	_, approved, err := c.loadExternalToolApprovals(hash)
	if err != nil {
		return err
	}
	if approved {
		return nil
	}
	ok, err := c.Confirm(ctx, fmt.Sprintf("Approve external auth tool for %s/%s?\n  %s\nCommand SHA-256: %s\nRun this command for auth? [y/N] ", apiName, profileName, commandLine, hash))
	if err != nil {
		return err
	}
	if !ok {
		if command := c.externalToolApproveCommand(apiName, profileName); command != "" {
			return fmt.Errorf("external-tool auth command was not approved; review it, then approve it without a prompt by running: %s", command)
		}
		return fmt.Errorf("external-tool auth command was not approved")
	}
	return c.recordExternalToolApprovals(hash)
}

// externalToolApproveCommand returns the command line that approves the
// external tools of apiName in the current invocation's config and command
// surface, or "" when this CLI does not expose the approve command.
func (c *CLI) externalToolApproveCommand(apiName, profileName string) string {
	words := []string{c.commandNameOrDefault()}
	if c.explicitConfigFlag != "" {
		words = append(words, "--rsh-config", shellQuoteHintWord(c.explicitConfigFlag))
	}
	switch {
	case !c.hasPromotedAPI():
		words = append(words, "api", "auth", "approve", shellQuoteHintWord(apiName))
	case !c.isPromotedAPI(apiName) || c.commandSurface.HideSupportCommands:
		return ""
	default:
		if ns := c.commandSurface.SupportCommandNamespace; ns != "" {
			words = append(words, ns)
		}
		words = append(words, "auth", "approve")
	}
	if profileName != "" && profileName != "default" {
		words = append(words, "--rsh-profile", shellQuoteHintWord(profileName))
	}
	return strings.Join(words, " ")
}

// shellQuoteHintWord single-quotes word for a POSIX shell when it contains
// anything beyond plain path characters.
func shellQuoteHintWord(word string) string {
	plain := word != ""
	for _, r := range word {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./:@%+=,", r)) {
			plain = false
			break
		}
	}
	if plain {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

// externalToolAuthTarget is one external-tool auth config of an API profile.
type externalToolAuthTarget struct {
	label       string
	commandLine string
}

// externalToolAuthTargets lists the external-tool commands a profile can run:
// its profile-level auth first, then credential bindings in ID order.
func (c *CLI) externalToolAuthTargets(apiName, profileName string, prof *config.ProfileConfig) ([]externalToolAuthTarget, error) {
	var targets []externalToolAuthTarget
	add := func(label string, resolved resolvedAuthConfig) error {
		if resolved.Config == nil || resolved.Config.Type != "external-tool" {
			return nil
		}
		commandLine := resolved.Config.Params["commandline"]
		// A dynamic source would have to be run, or read from the environment
		// and printed, to learn the command line. Approval must do neither.
		for _, source := range []string{"env:", "command:"} {
			if strings.HasPrefix(commandLine, source) {
				return fmt.Errorf("%s: commandline comes from a %q source, which cannot be approved without a prompt; approve it at the interactive prompt or configure a literal command line", label, source)
			}
		}
		if commandLine != "" {
			targets = append(targets, externalToolAuthTarget{label: label, commandLine: commandLine})
		}
		return nil
	}
	resolved, err := c.resolveProfileAuth(apiName, profileName, prof)
	if err != nil {
		return nil, err
	}
	if err := add("profile auth", resolved); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(prof.Credentials))
	for id := range prof.Credentials {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		resolved, err := c.resolveCredentialAuth(apiName, profileName, id, prof.Credentials[id])
		if err != nil {
			return nil, err
		}
		if err := add("credential "+id, resolved); err != nil {
			return nil, err
		}
	}
	return targets, nil
}

func (c *CLI) runAPIAuthApprove(cmd *cobra.Command, args []string) error {
	apiName := args[0]
	profileName := c.profileFromCmd(cmd)
	_, prof, err := c.apiProfileForAuth(apiName, profileName, false)
	if err != nil {
		return err
	}
	targets, err := c.externalToolAuthTargets(apiName, profileName, prof)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return fmt.Errorf("profile %q of API %q has no external-tool auth to approve", profileName, apiName)
	}
	hashes := make([]string, len(targets))
	alreadyApproved := make([]bool, len(targets))
	for i, target := range targets {
		hashes[i] = externalToolCommandHash(target.commandLine)
		if _, alreadyApproved[i], err = c.loadExternalToolApprovals(hashes[i]); err != nil {
			return err
		}
	}
	if err := c.recordExternalToolApprovals(hashes...); err != nil {
		return err
	}
	for i, target := range targets {
		status := "Approved"
		if alreadyApproved[i] {
			status = "Already approved"
		}
		fmt.Fprintf(c.Stdout, "%s external auth tool for %s/%s (%s):\n  %s\nCommand SHA-256: %s\n", status, apiName, profileName, target.label, target.commandLine, hashes[i])
	}
	return nil
}

func externalToolCommandHash(commandLine string) string {
	sum := sha256.Sum256([]byte(commandLine))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (c *CLI) externalToolApprovalsPath() string {
	return filepath.Join(filepath.Dir(c.configFilePath()), "external-tool-approvals.json")
}

func (c *CLI) loadExternalToolApprovals(hash string) (map[string]bool, bool, error) {
	path := c.externalToolApprovalsPath()
	if insecure, err := config.ConfigFileHasInsecurePermissions(path); err != nil && !errors.Is(err, config.ErrPermissionCheckUnsupported) {
		return nil, false, err
	} else if insecure {
		return nil, false, fmt.Errorf("external-tool approvals %s is group/world-readable; run chmod 600 %s", path, path)
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return map[string]bool{}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var stored externalToolApprovals
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, false, fmt.Errorf("external-tool approvals: %w", err)
	}
	approvals := make(map[string]bool, len(stored.Approved))
	for _, approvedHash := range stored.Approved {
		approvals[approvedHash] = true
	}
	return approvals, approvals[hash], nil
}

// recordExternalToolApprovals adds hashes to the approvals file. The file is
// read, merged, and rewritten under one lock so concurrent approvals from
// other Restish processes are never lost.
func (c *CLI) recordExternalToolApprovals(hashes ...string) error {
	path := c.externalToolApprovalsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	lock, err := fileutil.LockSiblingFile(path)
	if err != nil {
		return err
	}
	defer lock.Close()

	approvals, _, err := c.loadExternalToolApprovals("")
	if err != nil {
		return err
	}
	changed := false
	for _, hash := range hashes {
		if !approvals[hash] {
			approvals[hash] = true
			changed = true
		}
	}
	if !changed {
		return nil
	}

	list := make([]string, 0, len(approvals))
	for hash := range approvals {
		list = append(list, hash)
	}
	sort.Strings(list)
	data, err := json.MarshalIndent(externalToolApprovals{Approved: list}, "", "  ")
	if err != nil {
		return err
	}
	return writeExternalToolApprovalsFile(path, append(data, '\n'))
}

func writeExternalToolApprovalsFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	if dirFile, err := os.Open(dir); err == nil {
		_ = dirFile.Sync()
		_ = dirFile.Close()
	}
	return nil
}
