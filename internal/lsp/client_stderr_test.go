package lsp

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
)

// TestMain lets the test binary stand in for a language server that prints an
// error and exits, as rustup's rust-analyzer proxy does without the component.
func TestMain(m *testing.M) {
	if msg := os.Getenv("LSP_TEST_FAIL_WITH"); msg != "" {
		_, _ = os.Stderr.WriteString(msg + "\n")
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// TestNewClient_StderrStaysOffTheTerminal verifies a failing server's stderr
// goes into the returned error and not to conduit's own stderr.
func TestNewClient_StderrStaysOffTheTerminal(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	const msg = "error: Unknown binary 'rust-analyzer'"
	_, cerr := newClientWithEnv(context.Background(), exe, nil, []string{"LSP_TEST_FAIL_WITH=" + msg})
	os.Stderr = old
	_ = w.Close()
	leaked, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}

	if cerr == nil || !strings.Contains(cerr.Error(), msg) {
		t.Errorf("err = %v, want it to carry the server's message", cerr)
	}
	if len(leaked) != 0 {
		t.Errorf("leaked to the terminal: %q", leaked)
	}
}

func TestTailBuffer_KeepsTheEnd(t *testing.T) {
	var b tailBuffer
	for range 3 {
		_, _ = b.Write([]byte(strings.Repeat("x", maxLogBytes)))
	}
	_, _ = b.Write([]byte("the end"))
	if got := b.String(); len(got) != maxLogBytes || !strings.HasSuffix(got, "the end") {
		t.Errorf("kept %d bytes ending %q", len(got), got[max(0, len(got)-10):])
	}
}
