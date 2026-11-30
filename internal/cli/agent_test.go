package cli

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestAgentSetupUsesArbitraryTargetAndDefaultsToAgents(t *testing.T) {
	command, _, err := agentCommand(&config{}).Find([]string{"setup"})
	if err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := command.Flags().Lookup("target").DefValue, filepath.Join(home, ".agents", "skills"); got != want {
		t.Fatalf("default target = %q, want %q", got, want)
	}

	target := filepath.Join(t.TempDir(), ".custom-agent")
	roots, err := skillRoots(target)
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) != 1 || roots[0] != target {
		t.Fatalf("skill roots = %q, want [%q]", roots, target)
	}
	if _, err := skillRoots(" "); err == nil {
		t.Fatal("accepted empty target")
	}
}

func TestParseSkillArchiveValidatesNameAndScope(t *testing.T) {
	archive := skillArchiveFixture(t, "acme", "voice", "version one")
	bundle, err := parseSkillArchive(archive, "acme", "voice")
	if err != nil {
		t.Fatal(err)
	}
	if bundle.name != "esap-acme-voice" {
		t.Fatalf("unexpected bundle: %#v", bundle)
	}
	if _, err := parseSkillArchive(archive, "other", "voice"); err == nil {
		t.Fatal("accepted cross-scoped archive")
	}
}

func TestParseSkillArchiveRejectsUnsafeEntries(t *testing.T) {
	valid := skillArchiveFixture(t, "acme", "voice", "safe")
	tests := map[string][]byte{
		"traversal":            rawSkillArchive(t, map[string]zipEntry{"esap-acme-voice/../outside": {data: []byte("bad")}}),
		"absolute":             rawSkillArchive(t, map[string]zipEntry{"/outside": {data: []byte("bad")}}),
		"multiple roots":       appendZipEntry(t, valid, "other/file", []byte("bad")),
		"symlink":              rawSkillArchive(t, map[string]zipEntry{"esap-acme-voice/link": {data: []byte("SKILL.md"), mode: os.ModeSymlink | 0o777}}),
		"oversized":            rawSkillArchive(t, map[string]zipEntry{"esap-acme-voice/large": {data: make([]byte, maxSkillFile+1)}}),
		"missing skill":        rawSkillArchive(t, map[string]zipEntry{"esap-acme-voice/note.txt": {data: []byte("bad")}}),
		"unclosed frontmatter": rawSkillArchive(t, map[string]zipEntry{"esap-acme-voice/SKILL.md": {data: []byte("---\nname: esap-acme-voice\n")}}),
	}
	for name, archive := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := parseSkillArchive(archive, "acme", "voice"); err == nil {
				t.Fatal("accepted unsafe archive")
			}
		})
	}
}

func TestInstallSkillBundleReinstallsManagedSkillAndRefusesUnmanagedPath(t *testing.T) {
	root := t.TempDir()
	bundleOne, _ := parseSkillArchive(skillArchiveFixture(t, "acme", "voice", "version one"), "acme", "voice")
	installed, err := installSkillBundle([]string{root}, bundleOne)
	if err != nil || len(installed) != 1 {
		t.Fatalf("initial install: paths=%v err=%v", installed, err)
	}
	marker, err := os.ReadFile(filepath.Join(installed[0], skillOwnershipMarker))
	if err != nil || string(marker) != skillOwnership(bundleOne.name) {
		t.Fatalf("ownership marker: content=%q err=%v", marker, err)
	}

	bundleTwo, _ := parseSkillArchive(skillArchiveFixture(t, "acme", "voice", "version two"), "acme", "voice")
	if _, err := installSkillBundle([]string{root}, bundleTwo); err != nil {
		t.Fatal(err)
	}
	otherBundle, _ := parseSkillArchive(skillArchiveFixture(t, "acme", "other", "other project"), "acme", "other")
	if _, err := installSkillBundle([]string{root}, otherBundle); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, otherBundle.name, "SKILL.md")); err != nil {
		t.Fatalf("second project did not coexist: %v", err)
	}
	skillPath := filepath.Join(root, bundleTwo.name, "SKILL.md")
	content, _ := os.ReadFile(skillPath)
	if !strings.Contains(string(content), "version two") {
		t.Fatalf("skill was not reinstalled: %s", content)
	}

	unmanagedRoot := t.TempDir()
	unmanaged := filepath.Join(unmanagedRoot, bundleTwo.name)
	if err := os.Mkdir(unmanaged, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unmanaged, "SKILL.md"), bundleTwo.files["SKILL.md"], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unmanaged, "note.txt"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	cleanRoot := t.TempDir()
	if _, err := installSkillBundle([]string{cleanRoot, unmanagedRoot}, bundleTwo); err == nil {
		t.Fatal("replaced unmanaged directory")
	}
	if _, err := os.Stat(filepath.Join(cleanRoot, bundleTwo.name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed multi-target install left a partial installation")
	}
	if data, _ := os.ReadFile(filepath.Join(unmanaged, "note.txt")); string(data) != "mine" {
		t.Fatal("unmanaged directory was modified")
	}
}

func TestSetupAgentSkillAlwaysInstallsLatest(t *testing.T) {
	archives := [][]byte{
		skillArchiveFixture(t, "acme", "voice", "version one"),
		skillArchiveFixture(t, "acme", "voice", "version two"),
	}
	calls := 0
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/ap/api/acme/voice/agent-skill" || request.Header.Get("Authorization") != "Bearer token" {
			t.Fatalf("unexpected request: %s %#v", request.URL.Path, request.Header)
		}
		if request.Header.Get("If-None-Match") != "" {
			t.Fatal("setup sent a conditional request")
		}
		archive := archives[calls]
		calls++
		return skillHTTPResponse(http.StatusOK, archive), nil
	})}
	cfg := &config{baseURL: "https://example.test", token: "token", member: "acme", project: "voice", timeout: 1, httpClient: client}
	root := t.TempDir()
	for range archives {
		command := &cobra.Command{}
		var output bytes.Buffer
		command.SetOut(&output)
		if err := setupAgentSkill(command, cfg, []string{root}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(output.String(), "Installed Agent Skill") {
			t.Fatalf("unexpected output: %q", output.String())
		}
	}
	content, err := os.ReadFile(filepath.Join(root, "esap-acme-voice", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "version two") {
		t.Fatalf("latest skill was not installed: %s", content)
	}
}

func TestSetupAgentSkillPreservesInstallAfterInvalidDownload(t *testing.T) {
	bundle, _ := parseSkillArchive(skillArchiveFixture(t, "acme", "voice", "original"), "acme", "voice")
	root := t.TempDir()
	if _, err := installSkillBundle([]string{root}, bundle); err != nil {
		t.Fatal(err)
	}
	original, _ := os.ReadFile(filepath.Join(root, bundle.name, "SKILL.md"))

	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return skillHTTPResponse(http.StatusOK, []byte("not a zip")), nil
	})}
	cfg := &config{baseURL: "https://example.test", token: "token", member: "acme", project: "voice", timeout: 1, httpClient: client}
	if err := setupAgentSkill(&cobra.Command{}, cfg, []string{root}); err == nil {
		t.Fatal("accepted invalid download")
	}
	after, _ := os.ReadFile(filepath.Join(root, bundle.name, "SKILL.md"))
	if !bytes.Equal(after, original) {
		t.Fatal("invalid download changed existing installation")
	}
}

func skillArchiveFixture(t *testing.T, member, project, body string) []byte {
	t.Helper()
	name := expectedSkillName(member, project)
	skill := []byte("---\nname: " + name + "\ndescription: Fixture.\n---\n" + body + "\n")
	return rawSkillArchive(t, map[string]zipEntry{
		name + "/SKILL.md": {data: skill},
	})
}

type zipEntry struct {
	data []byte
	mode os.FileMode
}

func rawSkillArchive(t *testing.T, entries map[string]zipEntry) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, entry := range entries {
		header := &zip.FileHeader{Name: name, Method: zip.Store}
		if entry.mode == 0 {
			entry.mode = 0o600
		}
		header.SetMode(entry.mode)
		file, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func appendZipEntry(t *testing.T, archive []byte, name string, data []byte) []byte {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	entries := make(map[string]zipEntry)
	for _, file := range reader.File {
		opened, _ := file.Open()
		content, _ := io.ReadAll(opened)
		opened.Close()
		entries[file.Name] = zipEntry{data: content, mode: file.Mode()}
	}
	entries[name] = zipEntry{data: data}
	return rawSkillArchive(t, entries)
}

func skillHTTPResponse(status int, body []byte) *http.Response {
	header := make(http.Header)
	header.Set("Content-Type", "application/zip")
	return &http.Response{
		StatusCode: status,
		Header:     header,
		Body:       io.NopCloser(bytes.NewReader(body)),
	}
}
