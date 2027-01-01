package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/icehunter/conduit/internal/server"
)

// runServe starts the local server spine (docs/DESKTOP-SERVER-API.md): an
// HTTP + SSE API over agent runs, sessions, permissions and settings for
// the desktop app and other local clients. The Tauri side only manages this
// process; all agent logic lives in Go.
//
//	conduit serve [--port N] [--port-file PATH] [--token TOKEN] [--cwd DIR]
func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	var (
		parent   bool
		port     int
		portFile string
		token    string
		cwd      string
	)
	fs.BoolVar(&parent, "parent-stdin", false, "shut down when the desktop closes stdin")
	fs.IntVar(&port, "port", 0, "TCP port to bind on 127.0.0.1 (0 = OS-assigned)")
	fs.StringVar(&portFile, "port-file", "", `write {"port":N,"token":"..."} JSON to this path (atomically) after listen`)
	fs.StringVar(&token, "token", "", "require this bearer token on every request (401 otherwise)")
	fs.StringVar(&cwd, "cwd", "", "default working directory for new sessions (default: the process cwd)")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: conduit serve [--port N] [--port-file PATH] [--token TOKEN] [--cwd DIR]")
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("serve: unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}

	if parent {
		token = os.Getenv("CONDUIT_SIDECAR_TOKEN")
		_ = os.Unsetenv("CONDUIT_SIDECAR_TOKEN")
		if token == "" {
			return fmt.Errorf("serve: desktop token required")
		}
	}
	srv, err := server.New(server.Options{
		Port:        port,
		PortFile:    portFile,
		Token:       token,
		Cwd:         cwd,
		WireVersion: Version,
	})
	if err != nil {
		return err
	}

	// SIGINT/SIGTERM cancel in-flight agent runs and drain the listener.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if parent {
		go func() { _, _ = io.Copy(io.Discard, os.Stdin); cancel() }()
	}
	return srv.Serve(ctx)
}
