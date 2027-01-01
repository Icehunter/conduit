package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/auth"
)

type connectionToken struct {
	Access, Refresh string
	Expiry          time.Time
}

type connectionGrant struct {
	Access     string `json:"access_token"`
	Refresh    string `json:"refresh_token"`
	Expires    int    `json:"expires_in"`
	Error      string `json:"error"`
	DeviceCode string `json:"device_code"`
	UserCode   string `json:"user_code"`
	Interval   int    `json:"interval"`
}

// Each server is the configured HTTPS installation root, including any path
// prefix. Never follow a redirect carrying the verifier, code or refresh token.
func requestGrant(ctx context.Context, endpoint string, form url.Values) (connectionGrant, error) {
	var grant connectionGrant
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil || req.URL.Scheme != "https" || req.URL.User != nil || req.URL.Hostname() == "" || req.URL.RawQuery != "" || req.URL.Fragment != "" {
		return grant, errors.New("invalid HTTPS connector endpoint")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	client := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return grant, ctx.Err()
		}
		return grant, errors.New("could not reach the connector over HTTPS")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusBadRequest {
		return grant, fmt.Errorf("connector returned HTTP %d. Check the application and server settings", resp.StatusCode)
	}
	const limit = 64 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(body) > limit || json.Unmarshal(body, &grant) != nil || (resp.StatusCode != http.StatusOK && grant.Error == "") {
		return connectionGrant{}, errors.New("unexpected response from the connector")
	}
	return grant, nil
}

func (g connectionGrant) token() (connectionToken, error) {
	switch g.Error {
	case "":
		if g.Access == "" || strings.ContainsAny(g.Access, "\r\n") || g.Expires < 0 || g.Expires > 1<<31-1 {
			return connectionToken{}, errors.New("invalid connector token response")
		}
		t := connectionToken{Access: g.Access, Refresh: g.Refresh}
		if g.Expires > 0 {
			t.Expiry = time.Now().Add(time.Duration(g.Expires) * time.Second)
		}
		return t, nil
	case "access_denied":
		return connectionToken{}, errors.New("authorization was declined")
	case "expired_token":
		return connectionToken{}, errors.New("authorization expired. Start again")
	case "invalid_grant":
		return connectionToken{}, errors.New("authorization is no longer valid. Sign in again")
	default:
		return connectionToken{}, errors.New("authorization failed. Check the public application ID or use an access token")
	}
}

func connectionTokenPath(provider string) string {
	switch provider {
	case "github", "gitea":
		return "/login/oauth/access_token"
	case "gitlab":
		return "/oauth/token"
	}
	return ""
}

func authorizeConnection(ctx context.Context, provider, server, clientID string, ready func(authURL, userCode string)) (connectionToken, error) {
	if err := ctx.Err(); err != nil {
		return connectionToken{}, err
	}
	if clientID == "" || connectionTokenPath(provider) == "" {
		return connectionToken{}, errors.New("a supported connector and public application ID are required")
	}
	server = strings.TrimRight(server, "/")
	if provider == "github" {
		return authorizeGitHubDevice(ctx, server, clientID, ready)
	}
	const callbackAddr = "127.0.0.1:17879"
	const redirect = "http://" + callbackAddr + "/callback"
	verifier, err := auth.GenerateVerifier()
	if err != nil {
		return connectionToken{}, fmt.Errorf("connector: generate verifier: %w", err)
	}
	state, err := auth.GenerateState()
	if err != nil {
		return connectionToken{}, fmt.Errorf("connector: generate state: %w", err)
	}
	listener, err := auth.NewCallbackListenerOnAddr(callbackAddr, "/callback")
	if err != nil {
		return connectionToken{}, errors.New("could not listen on port 17879. Close other sign-ins or use a token")
	}
	defer func() { _ = listener.Close() }() // Best-effort shutdown of the one-shot loopback server.
	if err := listener.Register(state); err != nil {
		return connectionToken{}, fmt.Errorf("connector: register state: %w", err)
	}
	path, scope := "/oauth/authorize", "read_api"
	if provider == "gitea" {
		path, scope = "/login/oauth/authorize", "read:repository read:user"
	}
	query := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirect},
		"state":                 {state},
		"scope":                 {scope},
		"code_challenge_method": {"S256"},
		"code_challenge":        {auth.S256Challenge(verifier)},
	}
	ready(server+path+"?"+query.Encode(), "")
	code, err := listener.Wait(ctx, state)
	if err != nil {
		if ctx.Err() != nil {
			return connectionToken{}, ctx.Err()
		}
		return connectionToken{}, errors.New("sign-in was declined or the callback did not match. Try again")
	}
	grant, err := requestGrant(ctx, server+connectionTokenPath(provider), url.Values{
		"client_id":     {clientID},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {redirect},
		"code":          {code},
		"code_verifier": {verifier},
	})
	if err != nil {
		return connectionToken{}, err
	}
	return grant.token()
}

func authorizeGitHubDevice(ctx context.Context, server, clientID string, ready func(string, string)) (connectionToken, error) {
	// GitHub App permissions come from the installation. Do not request a
	// blanket OAuth repo scope or reuse Copilot's device client ID.
	device, err := requestGrant(ctx, server+"/login/device/code", url.Values{"client_id": {clientID}})
	if err != nil {
		return connectionToken{}, err
	}
	if device.Error != "" || device.DeviceCode == "" || device.UserCode == "" || device.Expires <= 0 || device.Expires > 86400 || device.Interval > device.Expires {
		return connectionToken{}, errors.New("check the GitHub App client ID and enable device flow, or use a token")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(device.Expires)*time.Second)
	defer cancel()
	ready(server+"/login/device", device.UserCode)
	interval := time.Duration(device.Interval) * time.Second
	if device.Interval <= 0 {
		interval = 5 * time.Second
	}
	form := url.Values{
		"client_id":   {clientID},
		"device_code": {device.DeviceCode},
		"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
	}
	for {
		select {
		case <-ctx.Done():
			return connectionToken{}, ctx.Err()
		case <-time.After(interval):
		}
		g, err := requestGrant(ctx, server+connectionTokenPath("github"), form)
		if err != nil {
			return connectionToken{}, err
		}
		switch g.Error {
		case "authorization_pending":
		case "slow_down":
			interval += 5 * time.Second
		default:
			return g.token()
		}
	}
}

func refreshConnection(ctx context.Context, provider, server, clientID string, token connectionToken) (connectionToken, error) {
	path := connectionTokenPath(provider)
	if path == "" || token.Refresh == "" || clientID == "" {
		return connectionToken{}, errors.New("sign in again to renew this connection")
	}
	g, err := requestGrant(ctx, strings.TrimRight(server, "/")+path, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {token.Refresh},
		"client_id":     {clientID},
	})
	if err != nil {
		return connectionToken{}, err
	}
	next, err := g.token()
	if err != nil {
		return connectionToken{}, err
	}
	if next.Refresh == "" {
		next.Refresh = token.Refresh
	}
	return next, nil
}
