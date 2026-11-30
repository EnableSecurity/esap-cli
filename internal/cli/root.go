package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/EnableSecurity/esap-cli/internal/apiclient"
	"github.com/gorilla/websocket"
	"github.com/spf13/cobra"
)

type config struct {
	baseURL    string
	token      string
	member     string
	project    string
	output     string
	timeout    time.Duration
	httpClient *http.Client
}

const authSetupInstructions = `Authentication setup (Bash/Zsh):
  Create a local .env file containing:
    export ESAP_TOKEN="esap_your_token"
    export ESAP_MEMBER="MEMBER"
    export ESAP_PROJECT="PROJECT"
  Then run: chmod 600 .env && source ./.env

PowerShell (current session):
  $env:ESAP_TOKEN="esap_your_token"
  $env:ESAP_MEMBER="MEMBER"
  $env:ESAP_PROJECT="PROJECT"

The API URL defaults to https://www.attackplatform.io. Override it with ESAP_BASE_URL when needed.
Only source .env files you trust; for automation, supply ESAP_TOKEN from a secret manager.
Member and project can also be passed with --member and --project.`

func Execute(version string, info *debug.BuildInfo) error {
	cfg := config{
		baseURL: env("ESAP_BASE_URL", apiclient.DefaultBaseURL),
		token:   os.Getenv("ESAP_TOKEN"),
		member:  os.Getenv("ESAP_MEMBER"),
		project: os.Getenv("ESAP_PROJECT"),
		output:  env("ESAP_OUTPUT", "pretty"),
		timeout: 30 * time.Second,
	}

	root := &cobra.Command{
		Use:           "esap",
		Short:         "CLI client for the Enable Security Attack Platform API",
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	root.PersistentFlags().StringVar(&cfg.baseURL, "base-url", cfg.baseURL, "Enable Security Attack Platform base URL")
	root.PersistentFlags().StringVar(&cfg.token, "token", cfg.token, "project API bearer token (may appear in shell history and process listings; prefer ESAP_TOKEN)")
	root.PersistentFlags().Lookup("token").DefValue = ""
	root.PersistentFlags().StringVar(&cfg.member, "member", cfg.member, "project member scope")
	root.PersistentFlags().StringVar(&cfg.project, "project", cfg.project, "project scope")
	root.PersistentFlags().StringVarP(&cfg.output, "output", "o", cfg.output, "output mode: pretty, json, raw")
	root.PersistentFlags().DurationVar(&cfg.timeout, "timeout", cfg.timeout, "HTTP timeout")

	root.AddCommand(
		aboutCommand(version),
		updateCommand(&cfg, installedRevision(version, info)),
		authCommand(&cfg),
		versionCommand(&cfg),
		projectsCommand(&cfg),
		projectCommand(&cfg),
		ipsCommand(&cfg),
		runningCommand(&cfg),
		stopCommand(&cfg),
		wsTokenCommand(&cfg),
		modulesCommand(&cfg),
		runsCommand(&cfg),
		schedulesCommand(&cfg),
		agentCommand(&cfg),
	)

	return root.Execute()
}

func aboutCommand(version string) *cobra.Command {
	return &cobra.Command{
		Use:   "about",
		Short: "Print CLI build information",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "esap %s\n", version)
			return err
		},
	}
}

func authCommand(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "auth",
		Short: "Check project authentication settings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var missing []string
			if strings.TrimSpace(cfg.token) == "" {
				missing = append(missing, "ESAP_TOKEN")
			}
			if strings.TrimSpace(cfg.member) == "" {
				missing = append(missing, "ESAP_MEMBER")
			}
			if strings.TrimSpace(cfg.project) == "" {
				missing = append(missing, "ESAP_PROJECT")
			}
			if len(missing) != 0 {
				return authSetupError(fmt.Errorf("missing authentication settings: %s", strings.Join(missing, ", ")))
			}

			client, err := newClient(cfg)
			if err != nil {
				return authSetupError(err)
			}
			member, project := strings.TrimSpace(cfg.member), strings.TrimSpace(cfg.project)
			response, err := client.Request(cmd.Context(), http.MethodGet, projectPath(member, project), nil, "")
			if err != nil {
				return authSetupError(err)
			}
			var details struct {
				ID          string `json:"id"`
				ProjectName string `json:"project_name"`
			}
			if err := json.Unmarshal(response.Body, &details); err != nil || details.ID == "" || details.ProjectName == "" {
				return authSetupError(fmt.Errorf("unexpected project response"))
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Authentication is valid for %s/%s.\n", member, project)
			return err
		},
	}
}

func authSetupError(reason error) error {
	return fmt.Errorf("%w\n\n%s", reason, authSetupInstructions)
}

func versionCommand(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Get upstream API version through the UI endpoint",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return doAndPrint(cmd, cfg, http.MethodGet, "/ap/api/version", nil, "")
		},
	}
}

func projectsCommand(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "projects",
		Short: "List accessible projects",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return doAndPrint(cmd, cfg, http.MethodGet, "/ap/api/projects", nil, "")
		},
	}
}

func projectCommand(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "project",
		Short: "Get project details",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := projectPathFromConfig(cfg)
			if err != nil {
				return err
			}
			return doAndPrint(cmd, cfg, http.MethodGet, path, nil, "")
		},
	}
}

func ipsCommand(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "ips",
		Short: "Get current project IP information",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := projectPathFromConfig(cfg)
			if err != nil {
				return err
			}
			return doAndPrint(cmd, cfg, http.MethodGet, path+"/ips", nil, "")
		},
	}
}

func runningCommand(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "running",
		Short: "Show the running module for a project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := projectPathFromConfig(cfg)
			if err != nil {
				return err
			}
			return doAndPrint(cmd, cfg, http.MethodGet, path+"/running", nil, "")
		},
	}
}

func stopCommand(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the running module for a project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := projectPathFromConfig(cfg)
			if err != nil {
				return err
			}
			return doAndPrint(cmd, cfg, http.MethodPost, path+"/stop", nil, "")
		},
	}
}

func wsTokenCommand(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "wstoken",
		Short: "Create a short-lived WebSocket token",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := projectPathFromConfig(cfg)
			if err != nil {
				return err
			}
			return doAndPrint(cmd, cfg, http.MethodGet, path+"/wstoken", nil, "")
		},
	}
}

func modulesCommand(cfg *config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "modules",
		Short: "List, inspect, and run security modules",
	}

	cmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List modules for a project",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				path, err := projectPathFromConfig(cfg)
				if err != nil {
					return err
				}
				return doAndPrint(cmd, cfg, http.MethodGet, path+"/modules", nil, "")
			},
		},
		&cobra.Command{
			Use:   "get MODULE_ID",
			Short: "Get a module definition",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				basePath, err := projectPathFromConfig(cfg)
				if err != nil {
					return err
				}
				path := basePath + "/modules/" + url.PathEscape(args[0])
				return doAndPrint(cmd, cfg, http.MethodGet, path, nil, "")
			},
		},
		moduleRunCommand(cfg),
	)

	return cmd
}

func runsCommand(cfg *config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "runs",
		Short: "Inspect and monitor module runs",
	}
	var limit int
	var cursor string
	list := &cobra.Command{
		Use:   "list MODULE_ID",
		Short: "List a module's run history",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			basePath, err := projectPathFromConfig(cfg)
			if err != nil {
				return err
			}
			path := basePath + "/modules/" + url.PathEscape(args[0]) + "/runs"
			query := url.Values{}
			if cmd.Flags().Changed("limit") {
				query.Set("limit", strconv.Itoa(limit))
			}
			if cursor != "" {
				query.Set("cursor", cursor)
			}
			if encoded := query.Encode(); encoded != "" {
				path += "?" + encoded
			}
			return doAndPrint(cmd, cfg, http.MethodGet, path, nil, "")
		},
	}
	list.Flags().IntVar(&limit, "limit", 100, "maximum number of runs to return (1-200)")
	list.Flags().StringVar(&cursor, "cursor", "", "opaque next_cursor value from the previous page")
	cmd.AddCommand(
		list,
		&cobra.Command{
			Use:   "get MODULE_ID RUN_ID",
			Short: "Get one module run",
			Args:  cobra.ExactArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				basePath, err := projectPathFromConfig(cfg)
				if err != nil {
					return err
				}
				path := basePath + "/modules/" + url.PathEscape(args[0]) + "/runs/" + url.PathEscape(args[1])
				return doAndPrint(cmd, cfg, http.MethodGet, path, nil, "")
			},
		},
		runDownloadCommand(cfg),
		runPeekCommand(cfg),
		runWatchCommand(cfg),
	)
	return cmd
}

func runPeekCommand(cfg *config) *cobra.Command {
	var decodeData bool

	cmd := &cobra.Command{
		Use:   "peek",
		Short: "Print the current running module buffer and exit",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			conn, err := connectProjectWebSocket(cmd, cfg)
			if err != nil {
				return err
			}
			defer conn.Close()

			for {
				_, msg, err := conn.ReadMessage()
				if err != nil {
					return err
				}
				if _, ok := messageRunning(msg); ok {
					return nil
				}

				out := msg
				if decodeData {
					out = decodeWebSocketData(msg)
				}
				if _, err := cmd.OutOrStdout().Write(append(out, '\n')); err != nil {
					return err
				}
			}
		},
	}
	cmd.Flags().BoolVar(&decodeData, "decode-data", true, "add decoded data_text for base64 WebSocket log payloads")
	return cmd
}

func moduleRunCommand(cfg *config) *cobra.Command {
	var params []string
	var paramsJSON string

	cmd := &cobra.Command{
		Use:   "run MODULE_ID",
		Short: "Start a module run",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fields, err := parseStringParams(params, paramsJSON)
			if err != nil {
				return err
			}

			body := &bytes.Buffer{}
			writer := multipart.NewWriter(body)
			for key, value := range fields {
				if err := writer.WriteField(key, value); err != nil {
					return err
				}
			}
			if err := writer.Close(); err != nil {
				return err
			}

			basePath, err := projectPathFromConfig(cfg)
			if err != nil {
				return err
			}
			path := basePath + "/modules/" + url.PathEscape(args[0]) + "/run"
			return doAndPrint(cmd, cfg, http.MethodPost, path, body, writer.FormDataContentType())
		},
	}
	cmd.Flags().StringArrayVarP(&params, "param", "p", nil, "module parameter as key=value; repeatable")
	cmd.Flags().StringVar(&paramsJSON, "params-json", "", "JSON object of string module parameters")
	return cmd
}

func runDownloadCommand(cfg *config) *cobra.Command {
	var outputPath string
	cmd := &cobra.Command{
		Use:   "download MODULE_ID RUN_ID FILEPATH",
		Short: "Download a file from a run directory",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newClient(cfg)
			if err != nil {
				return err
			}
			basePath, err := projectPathFromConfig(cfg)
			if err != nil {
				return err
			}
			path := basePath + "/modules/" + url.PathEscape(args[0]) + "/runs/" + url.PathEscape(args[1]) + "/download/" + escapePath(args[2])
			resp, err := client.RequestStream(cmd.Context(), http.MethodGet, path, nil, "")
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if outputPath == "" || outputPath == "-" {
				_, err = io.Copy(cmd.OutOrStdout(), resp.Body)
				return err
			}
			dir := filepath.Dir(outputPath)
			if err := os.MkdirAll(dir, 0755); err != nil && dir != "." {
				return err
			}
			temp, err := os.CreateTemp(dir, "."+filepath.Base(outputPath)+".*")
			if err != nil {
				return err
			}
			defer temp.Close()
			defer os.Remove(temp.Name())
			if _, err := io.Copy(temp, resp.Body); err != nil {
				return err
			}
			if err := temp.Close(); err != nil {
				return err
			}
			return os.Rename(temp.Name(), outputPath)
		},
	}
	cmd.Flags().StringVarP(&outputPath, "file", "f", "", "write download to this file instead of stdout")
	return cmd
}

func runWatchCommand(cfg *config) *cobra.Command {
	var decodeData bool

	cmd := &cobra.Command{
		Use:   "watch",
		Short: "Stream project WebSocket messages as JSON lines",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			conn, err := connectProjectWebSocket(cmd, cfg)
			if err != nil {
				return err
			}
			defer conn.Close()

			for {
				_, msg, err := conn.ReadMessage()
				if err != nil {
					return err
				}
				out := msg
				if decodeData {
					out = decodeWebSocketData(msg)
				}
				if _, err := cmd.OutOrStdout().Write(append(out, '\n')); err != nil {
					return err
				}
				running, ok := messageRunning(out)
				if ok && !running {
					return nil
				}
			}
		},
	}
	cmd.Flags().BoolVar(&decodeData, "decode-data", true, "add decoded data_text for base64 WebSocket log payloads")
	return cmd
}

func connectProjectWebSocket(cmd *cobra.Command, cfg *config) (*websocket.Conn, error) {
	client, err := newClient(cfg)
	if err != nil {
		return nil, err
	}
	basePath, err := projectPathFromConfig(cfg)
	if err != nil {
		return nil, err
	}
	tokenResp, err := client.Request(cmd.Context(), http.MethodGet, basePath+"/wstoken", nil, "")
	if err != nil {
		return nil, err
	}
	token := strings.TrimSpace(string(tokenResp.Body))
	if token == "" {
		return nil, fmt.Errorf("empty WebSocket token")
	}

	wsURL := websocketURL(client.BaseURL(), cfg.member, cfg.project, token)
	conn, _, err := (&websocket.Dialer{HandshakeTimeout: cfg.timeout}).DialContext(cmd.Context(), wsURL, nil)
	if err != nil {
		return nil, err
	}
	return conn, nil
}

func schedulesCommand(cfg *config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "schedules",
		Short: "Manage scheduled module runs",
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List schedules",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				path, err := projectPathFromConfig(cfg)
				if err != nil {
					return err
				}
				return doAndPrint(cmd, cfg, http.MethodGet, path+"/schedules", nil, "")
			},
		},
		scheduleUpsertCommand(cfg, false),
		scheduleUpsertCommand(cfg, true),
		&cobra.Command{
			Use:   "delete SCHEDULE_ID",
			Short: "Delete a schedule",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				basePath, err := projectPathFromConfig(cfg)
				if err != nil {
					return err
				}
				path := basePath + "/schedules/" + url.PathEscape(args[0])
				return doAndPrint(cmd, cfg, http.MethodDelete, path, nil, "")
			},
		},
	)
	return cmd
}

func scheduleUpsertCommand(cfg *config, update bool) *cobra.Command {
	var schedule string
	var moduleID string
	var params []string
	var paramsJSON string

	use := "add MODULE_ID"
	short := "Add a schedule"
	method := http.MethodPost
	if update {
		use = "update SCHEDULE_ID"
		short = "Update a schedule"
		method = http.MethodPut
	}

	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if schedule == "" {
				return fmt.Errorf("--schedule is required")
			}
			if update && moduleID == "" {
				return fmt.Errorf("--module-id is required")
			}
			effectiveModuleID := args[0]
			if update {
				effectiveModuleID = moduleID
			}
			parsed, err := parseAnyParams(params, paramsJSON)
			if err != nil {
				return err
			}
			body, err := json.Marshal(map[string]any{
				"schedule": schedule,
				"moduleid": effectiveModuleID,
				"params":   parsed,
			})
			if err != nil {
				return err
			}

			path, err := projectPathFromConfig(cfg)
			if err != nil {
				return err
			}
			path += "/schedules"
			if update {
				path += "/" + url.PathEscape(args[0])
			}
			return doAndPrint(cmd, cfg, method, path, bytes.NewReader(body), "application/json")
		},
	}
	cmd.Flags().StringVar(&schedule, "schedule", "", "cron schedule, e.g. '*/15 * * * *'")
	if update {
		cmd.Flags().StringVar(&moduleID, "module-id", "", "module ID to run")
	}
	cmd.Flags().StringArrayVarP(&params, "param", "p", nil, "schedule parameter as key=value; repeatable")
	cmd.Flags().StringVar(&paramsJSON, "params-json", "", "JSON object of schedule parameters")
	return cmd
}

func doAndPrint(cmd *cobra.Command, cfg *config, method, path string, body io.Reader, contentType string) error {
	client, err := newClient(cfg)
	if err != nil {
		return err
	}
	resp, err := client.Request(cmd.Context(), method, path, body, contentType)
	if err != nil {
		return err
	}
	return writeOutput(cmd, cfg.output, resp.Body)
}

func newClient(cfg *config) (*apiclient.Client, error) {
	return apiclient.New(apiclient.Config{
		BaseURL:    cfg.baseURL,
		Token:      cfg.token,
		Timeout:    cfg.timeout,
		HTTPClient: cfg.httpClient,
	})
}

func writeOutput(cmd *cobra.Command, mode string, body []byte) error {
	switch mode {
	case "raw":
		_, err := cmd.OutOrStdout().Write(body)
		return err
	case "json":
		if len(body) == 0 {
			return nil
		}
		_, err := cmd.OutOrStdout().Write(append(body, '\n'))
		return err
	case "pretty", "":
		if json.Valid(body) {
			var pretty bytes.Buffer
			if err := json.Indent(&pretty, body, "", "  "); err != nil {
				return err
			}
			_, err := cmd.OutOrStdout().Write(append(pretty.Bytes(), '\n'))
			return err
		}
		_, err := cmd.OutOrStdout().Write(append(bytes.TrimRight(body, "\n"), '\n'))
		return err
	default:
		return fmt.Errorf("unsupported output mode %q", mode)
	}
}

func parseStringParams(values []string, rawJSON string) (map[string]string, error) {
	parsed := map[string]string{}
	if rawJSON != "" {
		if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
			return nil, fmt.Errorf("parse --params-json: %w", err)
		}
		if parsed == nil {
			return nil, fmt.Errorf("--params-json must be a JSON object")
		}
	}
	for _, value := range values {
		key, val, ok := strings.Cut(value, "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("parameter %q must use key=value syntax", value)
		}
		parsed[key] = val
	}
	return parsed, nil
}

func parseAnyParams(values []string, rawJSON string) (map[string]any, error) {
	parsed := map[string]any{}
	if rawJSON != "" {
		if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
			return nil, fmt.Errorf("parse --params-json: %w", err)
		}
		if parsed == nil {
			return nil, fmt.Errorf("--params-json must be a JSON object")
		}
	}
	for _, value := range values {
		key, val, ok := strings.Cut(value, "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("parameter %q must use key=value syntax", value)
		}
		parsed[key] = val
	}
	return parsed, nil
}

func projectPath(member, project string) string {
	return "/ap/api/" + url.PathEscape(member) + "/" + url.PathEscape(project)
}

func projectPathFromConfig(cfg *config) (string, error) {
	member := strings.TrimSpace(cfg.member)
	project := strings.TrimSpace(cfg.project)
	if member == "" || project == "" {
		return "", fmt.Errorf("project scope is required; set --member and --project or ESAP_MEMBER and ESAP_PROJECT")
	}
	return projectPath(member, project), nil
}

func escapePath(path string) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func websocketURL(base *url.URL, member, project, token string) string {
	u := *base
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	member = strings.TrimSpace(member)
	project = strings.TrimSpace(project)
	u.Path = "/ap/api/" + member + "/" + project + "/ws"
	u.RawPath = projectPath(member, project) + "/ws"
	u.RawQuery = url.Values{"s": []string{token}}.Encode()
	return u.String()
}

func decodeWebSocketData(message []byte) []byte {
	var decoded map[string]any
	if err := json.Unmarshal(message, &decoded); err != nil {
		return message
	}
	data, ok := decoded["data"].(string)
	if !ok || data == "" {
		return message
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return message
	}
	decoded["data_text"] = string(raw)
	out, err := json.Marshal(decoded)
	if err != nil {
		return message
	}
	return out
}

func messageRunning(message []byte) (bool, bool) {
	var decoded struct {
		Running *bool `json:"running"`
	}
	if err := json.Unmarshal(message, &decoded); err != nil || decoded.Running == nil {
		return false, false
	}
	return *decoded.Running, true
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
