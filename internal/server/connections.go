package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/credlock"
	"github.com/icehunter/conduit/internal/secure"
)

type connectionInfo struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Server   string `json:"server"`
	Login    string `json:"login"`
	Method   string `json:"method"`
	ClientID string `json:"clientId"`
}
type savedConnection struct {
	connectionInfo
	UserID int64
	Token  connectionToken
}
type connectionStore struct{ store secure.Storage }

const connectionKey = "desktop-review-connections-v1"

func canonicalServer(provider, raw string) (string, error) {
	bad := errors.New("enter an HTTPS server URL without credentials, query or fragment")
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 1024 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?#%\\") || strings.HasSuffix(u.Host, ":") {
		return "", bad
	}
	if port := u.Port(); port != "" {
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 {
			return "", bad
		}
	}
	u.Host = strings.ToLower(strings.TrimSuffix(u.Host, ":443"))
	u.Path = strings.TrimRight(u.Path, "/")
	if u.Path != "" {
		for _, seg := range strings.Split(u.Path[1:], "/") {
			if !reviewSegment.MatchString(seg) || seg == "." || seg == ".." {
				return "", bad
			}
		}
	}
	if provider != "github" && provider != "gitlab" && provider != "gitea" {
		return "", errors.New("unsupported repository service")
	}
	if (u.Host == "github.com" || u.Host == "gitlab.com") && u.Path != "" {
		return "", errors.New("enter only the server URL, without a project path")
	}
	return u.String(), nil
}

func connectionAPI(provider, server string) string {
	switch provider {
	case "github":
		if server == "https://github.com" {
			return "https://api.github.com"
		}
		return server + "/api/v3"
	case "gitlab":
		return server + "/api/v4"
	default:
		return server + "/api/v1"
	}
}

func (c *savedConnection) identify(ctx context.Context) error {
	if c.Token.Access == "" || strings.ContainsAny(c.Token.Access, "\r\n") || len(c.Token.Access) > 16384 {
		return errors.New("enter a valid access token")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, connectionAPI(c.Provider, c.Server)+"/user", nil)
	if err != nil {
		return errors.New("invalid server URL")
	}
	switch {
	case c.Method == "token" && c.Provider == "gitlab":
		req.Header.Set("PRIVATE-TOKEN", c.Token.Access)
	case c.Method == "token" && c.Provider == "gitea":
		req.Header.Set("Authorization", "token "+c.Token.Access)
	default:
		req.Header.Set("Authorization", "Bearer "+c.Token.Access)
	}
	req.Header.Set("Accept", "application/json")
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("could not reach the server over HTTPS")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("could not verify the account. Check the server URL, credential and read permissions")
	}
	var user struct {
		ID              int64
		Login, Username string
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&user) != nil || user.ID <= 0 {
		return errors.New("invalid account response")
	}
	c.UserID = user.ID
	c.Login = user.Login
	if c.Provider == "gitlab" {
		c.Login = user.Username
	}
	if c.Login == "" || len(c.Login) > 256 || c.Login == c.Token.Access {
		return errors.New("missing account name")
	}
	return nil
}

func (s *connectionStore) load() ([]savedConnection, error) {
	raw, err := s.store.Get("connections", connectionKey)
	if errors.Is(err, secure.ErrNotFound) {
		return nil, nil
	}
	var records []savedConnection
	if err != nil || json.Unmarshal(raw, &records) != nil {
		return nil, errors.New("could not read saved connections")
	}
	return records, nil
}

// Serialize credential rotation and edits across desktop windows. Never put
// secrets in the routing config, the project folder or the listing response.
func (s *connectionStore) edit(ctx context.Context, change func([]savedConnection) ([]savedConnection, error)) error {
	release, err := credlock.Acquire(ctx, connectionKey)
	if err != nil {
		return errors.New("connection storage busy. Retry shortly")
	}
	defer release()
	records, err := s.load()
	if err != nil {
		return err
	}
	next, err := change(records)
	if err != nil || next == nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	raw, err := json.Marshal(next)
	if err != nil || s.store.Set("connections", connectionKey, raw) != nil {
		return errors.New("could not save connections")
	}
	return nil
}
func (s *connectionStore) add(ctx context.Context, c savedConnection) error {
	if err := c.identify(ctx); err != nil {
		return err
	}
	return s.edit(ctx, func(rows []savedConnection) ([]savedConnection, error) {
		for i, prev := range rows {
			if prev.Provider == c.Provider && prev.Server == c.Server && prev.UserID == c.UserID {
				c.ID = prev.ID
				rows[i] = c
				return rows, nil
			}
		}
		c.ID = api.NewUUID()
		return append(rows, c), nil
	})
}

var missingConnection = errors.New("account unavailable. Reconnect in Settings → Connections")

func (s *connectionStore) credential(ctx context.Context, id, provider string) (server, token, method string, err error) {
	err = s.edit(ctx, func(rows []savedConnection) ([]savedConnection, error) {
		for i := range rows {
			r := &rows[i]
			if r.ID != id || r.Provider != provider {
				continue
			}
			if normalized, e := canonicalServer(provider, r.Server); e != nil || normalized != r.Server {
				return nil, missingConnection
			}
			refresh := r.Method == "oauth" && !r.Token.Expiry.IsZero() && time.Until(r.Token.Expiry) < time.Minute
			if refresh {
				updated, e := refreshConnection(ctx, r.Provider, r.Server, r.ClientID, r.Token)
				if e != nil || updated.Access == "" {
					return nil, missingConnection
				}
				r.Token = updated
			}
			server, token, method = r.Server, r.Token.Access, r.Method
			if refresh {
				return rows, nil
			}
			return nil, nil
		}
		return nil, missingConnection
	})
	return
}

func (s *connectionStore) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		rows, err := s.load()
		if err != nil {
			writeError(w, 500, "connections", err.Error())
			return
		}
		info := make([]connectionInfo, 0, len(rows))
		for _, row := range rows {
			info = append(info, row.connectionInfo)
		}
		writeJSON(w, 200, info)
		return
	}
	var req struct{ Action, Provider, Server, Token, ID string }
	if !decodeJSON(w, r, &req) {
		return
	}
	var err error
	switch req.Action {
	case "add":
		var server string
		server, err = canonicalServer(req.Provider, req.Server)
		if err == nil {
			err = s.add(r.Context(), savedConnection{connectionInfo: connectionInfo{Provider: req.Provider, Server: server, Method: "token"}, Token: connectionToken{Access: strings.TrimSpace(req.Token)}})
		}
	case "remove":
		err = s.edit(r.Context(), func(rows []savedConnection) ([]savedConnection, error) {
			for i, row := range rows {
				if row.ID == req.ID {
					return slices.Delete(rows, i, i+1), nil
				}
			}
			return nil, missingConnection
		})
	default:
		err = errors.New("invalid connection action")
	}
	if err != nil {
		writeError(w, 400, "connections", err.Error())
		return
	}
	writeJSON(w, 200, struct{}{})
}
