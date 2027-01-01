package session

import (
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestRackRoundTrip(t *testing.T) {
	var mu sync.Mutex
	var data []byte
	var key string
	offline := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if offline || r.Header.Get("Authorization") != "fixture" {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		q := r.URL.Query()
		if r.Method == http.MethodPost {
			if key == "" {
				key = q.Get("request")
				data, _ = io.ReadAll(r.Body)
				http.Error(w, "lost confirmation", http.StatusServiceUnavailable)
				return
			}
			if q.Get("request") != key {
				http.Error(w, "different request", http.StatusConflict)
				return
			}
			fmt.Fprint(w, len(data))
			return
		}
		if q.Get("sid") == "" {
			fmt.Fprint(w, `[{"ID":"fixture","Title":"Hello","Size":123,"Lines":1}]`)
			return
		}
		w.Header().Set("X-Size", fmt.Sprint(len(data)))
		gz := gzip.NewWriter(w)
		_, _ = gz.Write(data)
		_ = gz.Close()
	}))
	defer srv.Close()
	oldURL, oldToken := endpoint, rackToken
	endpoint, rackToken = srv.URL, "fixture"
	defer func() { endpoint, rackToken = oldURL, oldToken }()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s, err := New("/work/repo", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Append(Entry{Type: "message", Message: []byte(`{"role":"user","content":"hello"}`)}); err != nil {
		t.Fatal(err)
	}
	entries, err := List("/work/repo")
	if err != nil || len(entries) != 1 || entries[0].Title != "Hello" {
		t.Fatal(err)
	}
	msgs, err := FromFile(entries[0].FilePath).LoadMessages()
	if err != nil || len(msgs) != 1 || msgs[0].Content[0].Text != "hello" {
		t.Fatal(err)
	}
	if _, err = os.Stat(s.FilePath); !os.IsNotExist(err) {
		t.Fatal("local file created")
	}
	mu.Lock()
	offline = true
	mu.Unlock()
	if err = os.MkdirAll(filepath.Dir(s.FilePath), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(s.FilePath, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.LoadMessages(); err == nil {
		t.Fatal("offline read fell back")
	}
	if err = s.SetTitle("changed"); err == nil {
		t.Fatal("offline write succeeded")
	}
	if b, e := os.ReadFile(s.FilePath); e != nil || string(b) != "old" {
		t.Fatal("original changed")
	}
}

func TestRackStorageOptIn(t *testing.T) {
	old := rackToken
	t.Cleanup(func() { rackToken = old })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CONDUIT_CONFIG_DIR", home)
	dir := filepath.Join(home, ".config", "conduit-rack")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureRack(); err != nil || Remote() {
		t.Fatalf("default must stay local: %v", err)
	}
	for _, tc := range []struct {
		name        string
		remote, bad bool
	}{{"postgresql", true, false}, {"local", false, false}, {"postgre", false, true}} {
		if err := os.WriteFile(filepath.Join(home, "conduit.json"), []byte(fmt.Sprintf(`{"sessionStorage":%q}`, tc.name)), 0600); err != nil {
			t.Fatal(err)
		}
		if err := ConfigureRack(); (err != nil) != tc.bad || Remote() != tc.remote {
			t.Fatalf("%s remote=%t err=%v", tc.name, Remote(), err)
		}
	}
}

func TestRackEndpoint(t *testing.T) {
	for _, tc := range []struct{ origin, want string }{
		{"", legacyEndpoint},
		{"https://example.org:443/", "https://example.org:443/v1/conduit"},
		{"http://example.org", ""}, {"https://name@example.org", ""},
		{"https://example.org/file", ""}, {"https://example.org/?q=1", ""},
		{"https://example.org/#test", ""}, {"https://", ""},
	} {
		got, err := rackEndpoint(tc.origin)
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("origin %q returned %q, %v", tc.origin, got, err)
		}
	}
}
