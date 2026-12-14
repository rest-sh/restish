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
	approvals, approved, err := c.loadExternalToolApprovals(hash)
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
		return fmt.Errorf("external-tool auth command was not approved; review it and run %q to approve it without a prompt", c.externalToolApproveCommand(apiName, profileName))
	}
	approvals[hash] = true
	return c.saveExternalToolApprovals(approvals)
}

func (c *CLI) externalToolApproveCommand(apiName, profileName string) string {
	command := c.commandNameOrDefault() + " api auth approve " + apiName
	if c.isPromotedAPI(apiName) {
		command = c.commandNameOrDefault() + " auth approve"
	}
	if profileName != "" && profileName != "default" {
		command += " --rsh-profile " + profileName
	}
	return command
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
		commandLine, err := c.resolveAuthParam(resolved.Config.Params["commandline"])
		if err != nil {
			return fmt.Errorf("auth param %q: %w", "commandline", err)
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
	for _, target := range targets {
		hash := externalToolCommandHash(target.commandLine)
		approvals, approved, err := c.loadExternalToolApprovals(hash)
		if err != nil {
			return err
		}
		status := "Approved"
		if approved {
			status = "Already approved"
		} else {
			approvals[hash] = true
			if err := c.saveExternalToolApprovals(approvals); err != nil {
				return err
			}
		}
		fmt.Fprintf(c.Stdout, "%s external auth tool for %s/%s (%s):\n  %s\nCommand SHA-256: %s\n", status, apiName, profileName, target.label, target.commandLine, hash)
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

func (c *CLI) saveExternalToolApprovals(approvals map[string]bool) error {
	path := c.externalToolApprovalsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	lock, err := fileutil.LockSiblingFile(path)
	if err != nil {
		return err
	}
	defer lock.Close()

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
