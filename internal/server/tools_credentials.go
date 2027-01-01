package server

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"time"

	"github.com/icehunter/conduit/internal/auth"
	"github.com/icehunter/conduit/internal/mcp"
	"github.com/icehunter/conduit/internal/secure"
)

// Names alone are not unique across checkouts. Never present a saved bearer
// to a server with a changed origin, path, headers or configuration source.
type desktopMCPStore struct {
	store secure.Storage
	keys  map[string]string
}

func newMCPStore(cwd string, configs map[string]mcp.ServerConfig) desktopMCPStore {
	s := desktopMCPStore{store: secure.NewDefault(), keys: map[string]string{}}
	for name, cfg := range configs {
		s.keys[name] = fmt.Sprintf("desktop-mcp-%x", sha256.Sum256([]byte(cwd+"\x00"+name+"\x00"+serverIdentity(cfg))))
	}
	return s
}
func (s desktopMCPStore) Get(service, name string) ([]byte, error) {
	if s.keys[name] == "" {
		return nil, secure.ErrNotFound
	}
	return s.store.Get(service, s.keys[name])
}
func (s desktopMCPStore) Set(service, name string, value []byte) error {
	if s.keys[name] == "" {
		return secure.ErrNotFound
	}
	return s.store.Set(service, s.keys[name], value)
}
func (s desktopMCPStore) Delete(service, name string) error {
	if s.keys[name] == "" {
		return secure.ErrNotFound
	}
	return s.store.Delete(service, s.keys[name])
}

type mcpBrowser struct{ cancel context.CancelFunc }

func (b mcpBrowser) Open(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		b.cancel()
		return fmt.Errorf("invalid authorization URL")
	}
	if err := (auth.SystemBrowser{}).Open(raw); err != nil {
		b.cancel()
		return fmt.Errorf("open browser: %w", err)
	}
	return nil
}
func desktopMCPLogin(ctx context.Context, cwd, name string, cfg mcp.ServerConfig, trusted bool) (*desktopTest, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || (cfg.Type != "http" && cfg.Type != "sse") {
		return nil, fmt.Errorf("MCP sign-in requires an HTTPS server")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	tokens, err := mcp.PerformOAuthFlow(ctx, name, cfg.URL, nil, mcpBrowser{cancel})
	if err != nil {
		return nil, fmt.Errorf("MCP sign-in failed or cancelled. Verify OAuth discovery and dynamic client registration")
	}
	if err := mcp.SaveServerToken(newMCPStore(cwd, map[string]mcp.ServerConfig{name: cfg}), name, tokens); err != nil {
		return nil, fmt.Errorf("could not store MCP credentials")
	}
	return testDesktopServer(ctx, cwd, name, cfg, trusted)
}
