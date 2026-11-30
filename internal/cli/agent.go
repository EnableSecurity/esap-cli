package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

const (
	maxSkillArchive      = 4 * 1024 * 1024
	maxSkillFiles        = 200
	maxSkillFile         = 512 * 1024
	maxSkillExpanded     = 2 * 1024 * 1024
	skillOwnershipMarker = ".esap-managed"
)

var skillSlug = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

type skillBundle struct {
	name  string
	files map[string][]byte
}

type skillInstall struct {
	destination string
	stage       string
	backup      string
	existed     bool
}

func agentCommand(cfg *config) *cobra.Command {
	var target string
	home, _ := os.UserHomeDir()
	cmd := &cobra.Command{Use: "agent", Short: "Install the authenticated project Agent Skill"}
	setup := &cobra.Command{
		Use:   "setup",
		Short: "Install the authenticated project Agent Skill",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			roots, err := skillRoots(target)
			if err != nil {
				return err
			}
			return setupAgentSkill(cmd, cfg, roots)
		},
	}
	setup.Flags().StringVar(&target, "target", filepath.Join(home, ".agents", "skills"), "skill installation directory")
	cmd.AddCommand(setup)
	return cmd
}

func skillRoots(target string) ([]string, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return nil, errors.New("agent target is required")
	}
	root, err := filepath.Abs(target)
	if err != nil {
		return nil, err
	}
	return []string{root}, nil
}

func setupAgentSkill(cmd *cobra.Command, cfg *config, roots []string) error {
	if strings.TrimSpace(cfg.token) == "" {
		return errors.New("project API token is required; set ESAP_TOKEN")
	}
	basePath, err := projectPathFromConfig(cfg)
	if err != nil {
		return err
	}
	member, project := strings.TrimSpace(cfg.member), strings.TrimSpace(cfg.project)
	if !skillSlug.MatchString(member) || !skillSlug.MatchString(project) {
		return errors.New("member and project must be lowercase hyphenated slugs")
	}
	client, err := newClient(cfg)
	if err != nil {
		return err
	}
	requestContext := cmd.Context()
	if requestContext == nil {
		requestContext = context.Background()
	}
	request, err := client.NewRequest(requestContext, http.MethodGet, basePath+"/agent-skill", nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/zip")
	response, err := client.DoLimit(request, maxSkillArchive)
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected agent skill response status %d", response.StatusCode)
	}
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/zip" {
		return fmt.Errorf("agent skill response has invalid Content-Type %q", response.Header.Get("Content-Type"))
	}
	bundle, err := parseSkillArchive(response.Body, member, project)
	if err != nil {
		return err
	}
	installed, err := installSkillBundle(roots, bundle)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Installed Agent Skill %s into:\n  %s\n", bundle.name, strings.Join(installed, "\n  "))
	return err
}

func parseSkillArchive(data []byte, member, project string) (*skillBundle, error) {
	if len(data) == 0 || len(data) > maxSkillArchive {
		return nil, errors.New("agent skill archive exceeds download size limit")
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("read agent skill archive: %w", err)
	}
	if len(archive.File) == 0 || len(archive.File) > maxSkillFiles {
		return nil, errors.New("agent skill archive has an invalid file count")
	}
	files := make(map[string][]byte, len(archive.File))
	root := ""
	total := uint64(0)
	for _, entry := range archive.File {
		if entry.FileInfo().IsDir() || !entry.Mode().IsRegular() || strings.Contains(entry.Name, "\\") || path.IsAbs(entry.Name) || path.Clean(entry.Name) != entry.Name {
			return nil, fmt.Errorf("agent skill archive has invalid entry %q", entry.Name)
		}
		parts := strings.SplitN(entry.Name, "/", 2)
		if len(parts) != 2 || !validSkillPath(parts[1]) {
			return nil, fmt.Errorf("agent skill archive entry %q is outside one top-level directory", entry.Name)
		}
		if root == "" {
			root = parts[0]
		} else if parts[0] != root {
			return nil, errors.New("agent skill archive has multiple top-level directories")
		}
		if _, exists := files[parts[1]]; exists {
			return nil, fmt.Errorf("agent skill archive has duplicate entry %q", parts[1])
		}
		if entry.UncompressedSize64 > maxSkillFile || total+entry.UncompressedSize64 > maxSkillExpanded {
			return nil, errors.New("agent skill archive exceeds expanded size limits")
		}
		reader, err := entry.Open()
		if err != nil {
			return nil, err
		}
		content, readErr := io.ReadAll(io.LimitReader(reader, maxSkillFile+1))
		closeErr := reader.Close()
		if readErr != nil {
			return nil, readErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if len(content) > maxSkillFile {
			return nil, fmt.Errorf("agent skill file %q exceeds size limit", parts[1])
		}
		total += uint64(len(content))
		if total > maxSkillExpanded {
			return nil, errors.New("agent skill archive exceeds expanded size limit")
		}
		files[parts[1]] = content
	}
	bundle, err := validateSkillFiles(files, member, project)
	if err != nil {
		return nil, err
	}
	if root != bundle.name {
		return nil, errors.New("agent skill archive directory does not match project")
	}
	return bundle, nil
}

func validateSkillFiles(files map[string][]byte, member, project string) (*skillBundle, error) {
	name := expectedSkillName(member, project)
	if !skillSlug.MatchString(name) || skillFrontmatterName(files["SKILL.md"]) != name {
		return nil, errors.New("agent skill SKILL.md is missing or has the wrong name")
	}
	return &skillBundle{name: name, files: files}, nil
}

func readInstalledSkill(destination, expectedName string) (*skillBundle, bool, error) {
	info, err := os.Lstat(destination)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, false, fmt.Errorf("refusing to replace unmanaged path %s", destination)
	}
	unmanaged := fmt.Errorf("refusing to replace unmanaged Agent Skill %s", destination)
	markerPath := filepath.Join(destination, skillOwnershipMarker)
	markerInfo, err := os.Lstat(markerPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, unmanaged
	}
	if err != nil {
		return nil, false, err
	}
	if !markerInfo.Mode().IsRegular() || markerInfo.Mode()&os.ModeSymlink != 0 {
		return nil, false, unmanaged
	}
	marker, err := os.ReadFile(markerPath)
	if err != nil {
		return nil, false, err
	}
	if string(marker) != skillOwnership(expectedName) {
		return nil, false, unmanaged
	}
	files := make(map[string][]byte)
	total := int64(0)
	err = filepath.WalkDir(destination, func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if filePath == destination {
			return nil
		}
		relative, err := filepath.Rel(destination, filePath)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if entry.IsDir() || relative == skillOwnershipMarker {
			return nil
		}
		info, err := entry.Info()
		if err != nil || entry.Type()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("installed Agent Skill has invalid file %q", relative)
		}
		if info.Size() > maxSkillFile || total+info.Size() > maxSkillExpanded || len(files) >= maxSkillFiles {
			return errors.New("installed Agent Skill exceeds safety limits")
		}
		content, err := os.ReadFile(filePath)
		if err != nil {
			return err
		}
		total += int64(len(content))
		files[relative] = content
		return nil
	})
	if err != nil {
		return nil, false, fmt.Errorf("refusing to replace unmanaged Agent Skill %s: %w", destination, err)
	}
	if skillFrontmatterName(files["SKILL.md"]) != expectedName {
		return nil, false, fmt.Errorf("refusing to replace unmanaged Agent Skill %s", destination)
	}
	return &skillBundle{name: expectedName, files: files}, true, nil
}

func installSkillBundle(roots []string, bundle *skillBundle) ([]string, error) {
	plans := make([]*skillInstall, 0, len(roots))
	defer func() { cleanupSkillPlans(plans) }()
	for _, root := range roots {
		if err := os.MkdirAll(root, 0o700); err != nil {
			return nil, err
		}
		destination := filepath.Join(root, bundle.name)
		_, exists, err := readInstalledSkill(destination, bundle.name)
		if err != nil {
			return nil, err
		}
		stage, err := os.MkdirTemp(root, ".agent-skill-install-")
		if err != nil {
			return nil, err
		}
		plan := &skillInstall{destination: destination, stage: stage, existed: exists}
		plans = append(plans, plan)
		if err := writeSkillFiles(stage, bundle.files); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(stage, skillOwnershipMarker), []byte(skillOwnership(bundle.name)), 0o600); err != nil {
			return nil, err
		}
	}

	installed := make([]string, 0, len(plans))
	for index, plan := range plans {
		if plan.existed {
			backup, err := os.MkdirTemp(filepath.Dir(plan.destination), ".agent-skill-backup-")
			if err != nil {
				rollbackSkillPlans(plans[:index])
				return nil, err
			}
			if err := os.Remove(backup); err != nil {
				_ = os.RemoveAll(backup)
				rollbackSkillPlans(plans[:index])
				return nil, err
			}
			plan.backup = backup
			if err := os.Rename(plan.destination, plan.backup); err != nil {
				rollbackSkillPlans(plans[:index])
				return nil, err
			}
		}
		if err := os.Rename(plan.stage, plan.destination); err != nil {
			if plan.backup != "" {
				_ = os.Rename(plan.backup, plan.destination)
			}
			rollbackSkillPlans(plans[:index])
			return nil, err
		}
		plan.stage = ""
		installed = append(installed, plan.destination)
	}
	for _, plan := range plans {
		if plan.backup != "" {
			_ = os.RemoveAll(plan.backup)
		}
	}
	return installed, nil
}

func writeSkillFiles(root string, files map[string][]byte) error {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		destination := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(destination, files[name], 0o600); err != nil {
			return err
		}
	}
	return nil
}

func rollbackSkillPlans(plans []*skillInstall) {
	for index := len(plans) - 1; index >= 0; index-- {
		plan := plans[index]
		_ = os.RemoveAll(plan.destination)
		if plan.backup != "" {
			_ = os.Rename(plan.backup, plan.destination)
		}
	}
}

func cleanupSkillPlans(plans []*skillInstall) {
	for _, plan := range plans {
		if plan.stage != "" {
			_ = os.RemoveAll(plan.stage)
		}
	}
}

func skillOwnership(name string) string {
	return "managed by esap-cli\n" + name + "\n"
}

func validSkillPath(name string) bool {
	return name != "" && !strings.Contains(name, "\\") && !strings.ContainsRune(name, 0) && !path.IsAbs(name) && path.Clean(name) == name && name != ".." && !strings.HasPrefix(name, "../")
}

func skillFrontmatterName(data []byte) string {
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if len(lines) == 0 || lines[0] != "---" {
		return ""
	}
	name := ""
	found := false
	for _, line := range lines[1:] {
		if line == "---" {
			return name
		}
		if !found && strings.HasPrefix(line, "name:") {
			name = strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "name:")), `"'`)
			found = true
		}
	}
	return ""
}

func expectedSkillName(member, project string) string {
	base := "esap-" + member + "-" + project
	if len(base) <= 64 {
		return base
	}
	digest := sha256.Sum256([]byte(member + "/" + project))
	return strings.TrimRight(base[:55], "-") + "-" + hex.EncodeToString(digest[:])[:8]
}
