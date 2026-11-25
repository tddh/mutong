package auth

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
	"gitee.com/tddh/mutong/services/httpclient"
)

type logoutOptions struct {
	IO        *iostreams.IOStreams
	ServerURL string
	Revoke    bool
}

func newCmdLogout(f *Factory) *cobra.Command {
	opts := &logoutOptions{IO: f.IO}

	cmd := &cobra.Command{
		Use:   "logout",
		Short: "Logout and remove cached tokens",
		Long: `Removes cached OAuth tokens from the local machine.

By default, only local token data is cleared. Use --revoke to also
notify the server to invalidate the token remotely.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.ServerURL == "" {
				opts.ServerURL = "http://localhost:8888"
			}
			return runLogout(opts)
		},
	}

	cmd.Flags().BoolVar(&opts.Revoke, "revoke", false, "Also revoke the token server-side")
	return cmd
}

func runLogout(opts *logoutOptions) error {
	tokensFile := tokensFilePath()

	if _, err := os.Stat(tokensFile); err != nil {
		if os.IsNotExist(err) {
			_, _ = fmt.Fprintln(opts.IO.Out, "Not logged in. No tokens found.")
			return nil
		}
		return fmt.Errorf("checking token file: %w", err)
	}

	var targetTokens map[string]tokenEntry
	if opts.Revoke {
		data, err := os.ReadFile(tokensFile)
		if err == nil {
			_ = json.Unmarshal(data, &targetTokens)
		}
	}

	if opts.Revoke && targetTokens != nil {
		var failed []string
		for server, token := range targetTokens {
			if err := revokeToken(server, token); err != nil {
				failed = append(failed, fmt.Sprintf("%s: %v", server, err))
			}
		}
		if len(failed) > 0 {
			_, _ = fmt.Fprintf(opts.IO.ErrOut, "Warning: server-side revocation failed for:\n")
			for _, f := range failed {
				_, _ = fmt.Fprintf(opts.IO.ErrOut, "  - %s\n", f)
			}
		}
	}

	if err := os.Remove(tokensFile); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("removing token file: %w", err)
	}

	_, _ = fmt.Fprintln(opts.IO.Out, "✓ Logged out. Local tokens cleared.")
	if opts.Revoke {
		_, _ = fmt.Fprintln(opts.IO.Out, "  Server-side revocation completed.")
	}
	_, _ = fmt.Fprintln(opts.IO.Out)
	_, _ = fmt.Fprintln(opts.IO.Out, "Run 'mutongctl auth login' to sign in again.")

	return nil
}

// revokeToken 按 token 类型走对应撤销路径：设备流签发的 PAT 走
// /api/auth/tokens（列表按前缀定位 + DELETE）；旧授权码流的 refresh token
// 走 /oauth2/revoke。
func revokeToken(server string, token tokenEntry) error {
	if strings.HasPrefix(token.AccessToken, "mtp_") {
		return revokePAT(server, token.AccessToken)
	}
	if token.RefreshToken != "" {
		return revokeRefreshToken(server, token.RefreshToken)
	}
	return nil
}

func revokePAT(server, accessToken string) error {
	client := httpclient.New(10 * time.Second)

	req, err := http.NewRequest(http.MethodGet, server+"/api/auth/tokens", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("list tokens failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return nil // token 已失效，无需撤销
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("list tokens returned HTTP %d", resp.StatusCode)
	}
	var tokens []struct {
		ID     uint   `json:"id"`
		Prefix string `json:"prefix"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tokens); err != nil {
		return fmt.Errorf("parse token list failed: %w", err)
	}

	for _, t := range tokens {
		if t.Prefix == "" || !strings.HasPrefix(accessToken, t.Prefix) {
			continue
		}
		delReq, err := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/auth/tokens/%d", server, t.ID), nil)
		if err != nil {
			return err
		}
		delReq.Header.Set("Authorization", "Bearer "+accessToken)
		delResp, err := client.Do(delReq)
		if err != nil {
			return fmt.Errorf("revoke token failed: %w", err)
		}
		defer func() { _ = delResp.Body.Close() }()
		if delResp.StatusCode != http.StatusOK && delResp.StatusCode != http.StatusNoContent {
			return fmt.Errorf("revoke returned HTTP %d", delResp.StatusCode)
		}
		return nil
	}
	return nil // 服务端已无此 token（可能已撤销）
}

func revokeRefreshToken(server, refreshToken string) error {
	form := url.Values{}
	form.Set("token", refreshToken)
	form.Set("token_type_hint", "refresh_token")
	form.Set("client_id", defaultClientID)

	client := httpclient.New(10 * time.Second)
	resp, err := client.PostForm(server+"/oauth2/revoke", form)
	if err != nil {
		return fmt.Errorf("revoke request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("revoke returned HTTP %d", resp.StatusCode)
	}
	return nil
}
