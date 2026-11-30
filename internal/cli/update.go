package cli

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"runtime/debug"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const latestCommitURL = "https://api.github.com/repos/EnableSecurity/esap-cli/commits/main"

var pseudoVersion = regexp.MustCompile(`[-.]([0-9]{14})-([0-9a-f]{12,})$`)

type revision struct {
	Version   string `json:"version"`
	Ref       string `json:"ref,omitempty"`
	Timestamp string `json:"timestamp,omitempty"`
}

func installedRevision(version string, info *debug.BuildInfo) revision {
	installed := revision{Version: version}
	if info != nil {
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				installed.Ref = setting.Value
			case "vcs.time":
				if timestamp, err := time.Parse(time.RFC3339, setting.Value); err == nil {
					installed.Timestamp = timestamp.UTC().Format(time.RFC3339)
				}
			}
		}
	}
	if installed.Ref == "" {
		if match := pseudoVersion.FindStringSubmatch(version); match != nil {
			if timestamp, err := time.Parse("20060102150405", match[1]); err == nil {
				installed.Ref = match[2]
				installed.Timestamp = timestamp.UTC().Format(time.RFC3339)
			}
		}
	}
	return installed
}

func latestRevision(ctx context.Context, client *http.Client) (revision, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, latestCommitURL, nil)
	if err != nil {
		return revision{}, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "esap-cli")
	response, err := client.Do(request)
	if err != nil {
		return revision{}, fmt.Errorf("update check unavailable: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return revision{}, fmt.Errorf("update check unavailable: GitHub returned HTTP %d (the repository may still be private)", response.StatusCode)
	}
	var remote struct {
		SHA    string `json:"sha"`
		Commit struct {
			Committer struct {
				Date time.Time `json:"date"`
			} `json:"committer"`
		} `json:"commit"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&remote); err != nil {
		return revision{}, fmt.Errorf("invalid GitHub update response: %w", err)
	}
	ref := remote.SHA
	if remote.Commit.Committer.Date.IsZero() || (len(ref) != 40 && len(ref) != 64) {
		return revision{}, fmt.Errorf("GitHub update response lacks a commit ref or timestamp")
	}
	if _, err := hex.DecodeString(ref); err != nil {
		return revision{}, fmt.Errorf("GitHub update response has an invalid commit ref: %w", err)
	}
	return revision{Version: ref, Ref: ref, Timestamp: remote.Commit.Committer.Date.UTC().Format(time.RFC3339)}, nil
}

func updateCommand(cfg *config, installed revision) *cobra.Command {
	update := &cobra.Command{Use: "update", Short: "Check for CLI updates"}
	check := &cobra.Command{
		Use: "check", Short: "Compare this CLI with the GitHub main branch", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client := cfg.httpClient
			if client == nil {
				client = &http.Client{Timeout: cfg.timeout}
			}
			latest, err := latestRevision(cmd.Context(), client)
			if err != nil {
				return err
			}
			available := installed.Ref == "" || installed.Timestamp == "" || !strings.HasPrefix(latest.Ref, installed.Ref) || installed.Timestamp != latest.Timestamp || strings.HasSuffix(installed.Version, "-dirty")
			result := struct {
				Installed       revision `json:"installed"`
				Latest          revision `json:"latest"`
				UpdateAvailable bool     `json:"update_available"`
			}{installed, latest, available}
			switch cfg.output {
			case "json":
				return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
			case "pretty":
				if installed.Ref == "" {
					installed.Ref = "unknown"
				}
				if installed.Timestamp == "" {
					installed.Timestamp = "unknown"
				}
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "Installed: %s (%s, %s)\nLatest: %s (%s, %s)\nUpdate available: %t\n", installed.Version, installed.Ref, installed.Timestamp, latest.Version, latest.Ref, latest.Timestamp, available)
				return err
			default:
				return fmt.Errorf("update check supports only pretty or json output")
			}
		},
	}
	update.AddCommand(check)
	return update
}
