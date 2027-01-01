package server

import (
	"context"
	"errors"
	"syscall"
	"time"

	"github.com/icehunter/conduit/internal/provider/codex"
	"github.com/icehunter/conduit/internal/provider/copilot"
	"github.com/icehunter/conduit/internal/provider/xai"
	"github.com/icehunter/conduit/internal/secure"
)

func (l *desktopLogin) providerLogin(ctx context.Context, provider string) (map[string]any, error) {
	// CLI authorizers persist tokens on success. Stage them per attempt so
	// cancellation or a second account cannot overwrite an existing login.
	store := secure.NewMemoryStorage()
	if err := l.authorizeProvider(ctx, provider, store); err != nil {
		// Provider errors can include arbitrary response bodies. Only return
		// known, actionable information to the webview.
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case errors.Is(err, context.DeadlineExceeded):
			return nil, errors.New("sign-in expired, start again")
		case errors.Is(err, copilot.ErrNotAvailable):
			return nil, copilot.ErrNotAvailable
		case errors.Is(err, syscall.EADDRINUSE) && provider == "codex":
			return nil, errors.New("port 1455 is in use. Close the other Codex sign-in and retry")
		default:
			return nil, errors.New("could not authorize this account. Check your connection and try again")
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return saveOAuthProvider(ctx, provider, store)
}

func (l *desktopLogin) authorizeProvider(ctx context.Context, provider string, store secure.Storage) error {
	switch provider {
	case "copilot":
		a := copilot.NewAuthorizer(store)
		info, err := a.InitiateDeviceFlow(ctx)
		if err != nil {
			return err
		}
		l.ready <- map[string]string{"id": l.id, "authUrl": info.VerificationURI, "userCode": info.UserCode}
		if info.ExpiresIn > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, time.Duration(info.ExpiresIn)*time.Second)
			defer cancel()
		}
		_, err = a.PollToken(ctx, info.DeviceCode, info.Interval)
		return err
	case "codex":
		_, err := codex.NewAuthorizer(store).AuthorizeBrowserWithOpener(ctx, func(rawURL string) error {
			l.ready <- map[string]string{"id": l.id, "authUrl": rawURL}
			return nil
		})
		return err
	case "grok":
		flow, err := xai.StartBrowserFlow()
		if err != nil {
			return err
		}
		defer flow.Close()
		l.ready <- map[string]string{"id": l.id, "authUrl": flow.URL()}
		_, err = xai.NewAuthorizer(store).FinishBrowserFlow(ctx, flow)
		return err
	default:
		return errors.New("unsupported OAuth provider")
	}
}
