package auth

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
	"gitee.com/tddh/mutong/services/httpclient"
)

const (
	defaultClientID = "mutongctl"
	tokenFileMode   = 0o600
	deviceGrantType = "urn:ietf:params:oauth:grant-type:device_code"
)

// tokenEntry mirrors the JSON structure of ~/.mutong/tokens.json entries.
type tokenEntry struct {
	AccessToken  string    `json:"access_token"`
	TokenType    string    `json:"token_type"`
	RefreshToken string    `json:"refresh_token"`
	Expiry       time.Time `json:"expiry"`
}

type loginOptions struct {
	IO            *iostreams.IOStreams
	ServerURL     string
	HTTPClient    *http.Client
	NoBrowserFlag bool
}

func newCmdLogin(f *Factory) *cobra.Command {
	opts := &loginOptions{
		IO:         f.IO,
		HTTPClient: httpclient.New(30 * time.Second),
	}

	cmd := &cobra.Command{
		Use:   "login [-s server-url]",
		Short: "Login to Mutong server via OAuth 2.0 Device Authorization Grant",
		Long: `Authenticate with the Mutong server using the device authorization flow (RFC 8628).

1. CLI requests a device code and displays a short user code
2. Default browser opens the approval page (login required)
3. After you approve, the CLI obtains a personal access token (PAT)
4. Token is saved to ~/.mutong/tokens.json (valid for 1 day; re-login after expiry)`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.ServerURL == "" {
				opts.ServerURL = "http://localhost:8888"
			}
			return runLogin(opts)
		},
	}

	cmd.Flags().BoolVar(&opts.NoBrowserFlag, "no-browser", false, "Print the URL instead of opening the browser")

	return cmd
}

type deviceAuthResponse struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

func runLogin(opt *loginOptions) error {
	authz, err := requestDeviceCode(opt)
	if err != nil {
		return err
	}

	_, _ = fmt.Fprintf(opt.IO.Out, "Authenticate with Mutong server\n\n")
	_, _ = fmt.Fprintf(opt.IO.Out, "  Visit: %s\n", authz.VerificationURI)
	_, _ = fmt.Fprintf(opt.IO.Out, "  Code:  %s\n\n", authz.UserCode)

	approveURL := authz.VerificationURIComplete
	if approveURL == "" {
		approveURL = authz.VerificationURI
	}
	if opt.NoBrowserFlag {
		_, _ = fmt.Fprintf(opt.IO.Out, "➡ Open this URL to approve:\n   %s\n\n", approveURL)
	} else if err := openBrowser(approveURL); err != nil {
		_, _ = fmt.Fprintf(opt.IO.ErrOut, "Could not open browser: %v\n", err)
		_, _ = fmt.Fprintf(opt.IO.Out, "➡ Open this URL to approve:\n   %s\n\n", approveURL)
	} else {
		_, _ = fmt.Fprintf(opt.IO.Out, "➡ A browser window should open. If not, visit:\n   %s\n\n", approveURL)
	}
	_, _ = fmt.Fprintf(opt.IO.Out, "Waiting for approval... (press Ctrl+C to cancel)\n")

	token, err := pollDeviceToken(opt, authz)
	if err != nil {
		return err
	}

	if err := saveToken(opt.ServerURL, token); err != nil {
		return fmt.Errorf("[ERROR] 保存 token 失败 (exit_code=2)\n[CONTEXT] %v", err)
	}

	_, _ = fmt.Fprintln(opt.IO.Out)
	_, _ = fmt.Fprintf(opt.IO.Out, "✓ Logged in successfully!\n\n")
	_, _ = fmt.Fprintf(opt.IO.Out, "  Server:    %s\n", opt.ServerURL)
	_, _ = fmt.Fprintf(opt.IO.Out, "  Token:     %s\n", maskSecret(token.AccessToken))
	_, _ = fmt.Fprintf(opt.IO.Out, "  Expires:   %s\n", token.Expiry.Format("2006-01-02 15:04:05"))
	_, _ = fmt.Fprintf(opt.IO.Out, "  Token file: %s\n", tokensFilePath())
	return nil
}

func requestDeviceCode(opt *loginOptions) (*deviceAuthResponse, error) {
	form := url.Values{}
	form.Set("client_id", defaultClientID)
	form.Set("scope", "read write")

	resp, err := opt.HTTPClient.PostForm(opt.ServerURL+"/oauth2/device/auth", form)
	if err != nil {
		return nil, fmt.Errorf("[ERROR] 设备授权请求失败 (exit_code=4)\n[CONTEXT] server=%s\n[HINT] verify server is reachable", opt.ServerURL)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		var errResp struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&errResp)
		return nil, fmt.Errorf("[ERROR] 设备授权被拒绝 (exit_code=3)\n[CONTEXT] server returned %d: %s\n[HINT] check server logs", resp.StatusCode, errResp.Error)
	}

	var authz deviceAuthResponse
	if err := json.NewDecoder(resp.Body).Decode(&authz); err != nil {
		return nil, fmt.Errorf("[ERROR] 设备授权响应解析失败 (exit_code=1)\n[CONTEXT] %v", err)
	}
	if authz.DeviceCode == "" || authz.UserCode == "" {
		return nil, fmt.Errorf("[ERROR] 设备授权响应缺少 device_code/user_code (exit_code=1)\n[HINT] check server version")
	}
	return &authz, nil
}

func pollDeviceToken(opt *loginOptions, authz *deviceAuthResponse) (*tokenEntry, error) {
	interval := authz.Interval
	if interval <= 0 {
		interval = 5
	}
	expiresIn := authz.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = 600
	}
	deadline := time.Now().Add(time.Duration(expiresIn) * time.Second)

	for {
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("[ERROR] 设备代码已过期 (exit_code=3)\n[HINT] run 'mutongctl auth login' again")
		}
		time.Sleep(time.Duration(interval) * time.Second)

		form := url.Values{}
		form.Set("grant_type", deviceGrantType)
		form.Set("device_code", authz.DeviceCode)
		form.Set("client_id", defaultClientID)

		resp, err := opt.HTTPClient.PostForm(opt.ServerURL+"/oauth2/token", form)
		if err != nil {
			return nil, fmt.Errorf("[ERROR] token 轮询失败 (exit_code=4)\n[CONTEXT] %v\n[HINT] check network connectivity", err)
		}

		if resp.StatusCode == http.StatusOK {
			var result struct {
				AccessToken string `json:"access_token"`
				TokenType   string `json:"token_type"`
				ExpiresIn   int    `json:"expires_in"`
			}
			err := json.NewDecoder(resp.Body).Decode(&result)
			_ = resp.Body.Close()
			if err != nil || result.AccessToken == "" {
				return nil, fmt.Errorf("[ERROR] token 响应无效 (exit_code=1)\n[HINT] check server logs at /oauth2/token")
			}
			return &tokenEntry{
				AccessToken: result.AccessToken,
				TokenType:   result.TokenType,
				Expiry:      time.Now().Add(time.Duration(result.ExpiresIn) * time.Second),
			}, nil
		}

		var errResp struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&errResp)
		_ = resp.Body.Close()

		switch errResp.Error {
		case "authorization_pending":
			continue
		case "slow_down":
			interval += 5
			continue
		case "access_denied":
			return nil, fmt.Errorf("[ERROR] 授权被拒绝 (exit_code=3)\n[HINT] run 'mutongctl auth login' again if this was a mistake")
		case "expired_device_code":
			return nil, fmt.Errorf("[ERROR] 设备代码已过期 (exit_code=3)\n[HINT] run 'mutongctl auth login' again")
		default:
			return nil, fmt.Errorf("[ERROR] 获取 token 失败 (exit_code=3)\n[CONTEXT] %s (%s)\n[HINT] check server logs at /oauth2/token", errResp.Error, errResp.Description)
		}
	}
}

func saveToken(server string, token *tokenEntry) error {
	home, _ := os.UserHomeDir()
	tokensFile := filepath.Join(home, ".mutong", "tokens.json")

	if err := os.MkdirAll(filepath.Dir(tokensFile), 0o700); err != nil {
		return err
	}

	var tokens map[string]tokenEntry
	if data, err := os.ReadFile(tokensFile); err == nil {
		_ = json.Unmarshal(data, &tokens)
	}
	if tokens == nil {
		tokens = make(map[string]tokenEntry)
	}

	tokens[server] = *token

	data, err := json.MarshalIndent(tokens, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(tokensFile, data, tokenFileMode)
}

func tokensFilePath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".mutong", "tokens.json")
}

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "linux":
		cmd = exec.Command("xdg-open", url)
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", url)
	default:
		return fmt.Errorf("unsupported platform: %s", runtime.GOOS)
	}
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Start()
}

func maskSecret(token string) string {
	if len(token) <= 8 {
		return "****"
	}
	return token[:6] + "..." + token[len(token)-4:]
}
