package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/icehunter/conduit/internal/session"
)

func TestDesktopUploadRetention(t *testing.T) {
	srv, ts := newTestServer(t, Options{})
	cwd := srv.Cwd()
	original := filepath.Join(t.TempDir(), "original.txt")
	if err := os.WriteFile(original, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	list := func() []desktopUpload {
		t.Helper()
		var result []desktopUpload
		if code, raw := postJSON(t, ts, http.MethodGet, "/api/kept-uploads?cwd="+url.QueryEscape(cwd), nil, "", &result); code != 200 {
			t.Fatalf("%d %s", code, raw)
		}
		return result
	}
	for _, remove := range []bool{true, false} {
		id := createSession(t, ts, map[string]string{}, "")
		path := sessionPath(cwd, id)
		chat := session.FromFile(path)
		for _, role := range []string{"assistant", "user"} {
			data, err := json.Marshal(map[string]string{"role": role, "content": "prompt\n\n<file_content path=\"" + filepath.ToSlash(original) + "\">\nhello\n</file_content>\n\n<file_content path=\"../test.txt\">\nworld\n</file_content>"})
			if err != nil {
				t.Fatal(err)
			}
			if err := chat.Append(session.Entry{Type: "message", Message: data}); err != nil {
				t.Fatal(err)
			}
		}
		if rows := list(); len(rows) != 2 || rows[0].Text != "hello" || rows[1].Kept {
			t.Fatalf("uploads: %+v", rows)
		}
		endpoint := "/api/sessions/" + id + "/delete"
		if code, _ := postJSON(t, ts, http.MethodPost, endpoint, map[string]string{"cwd": t.TempDir()}, "", nil); code != 404 {
			t.Fatal(code)
		}
		state := srv.hub.get(id)
		state.tryStartRun(func() {})
		if code, _ := postJSON(t, ts, http.MethodPost, endpoint, map[string]string{"cwd": cwd}, "", nil); code != 409 {
			t.Fatal(code)
		}
		state.finishRun(false)
		if code, raw := postJSON(t, ts, http.MethodPost, endpoint, map[string]any{"cwd": cwd, "removeUploads": remove}, "", nil); code != 204 {
			t.Fatalf("%d %s", code, raw)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("chat not deleted")
		}
		rows := list()
		if remove && len(rows) != 0 || !remove && len(rows) != 2 {
			t.Fatalf("retention: %+v", rows)
		}
		for _, row := range rows {
			if !row.Kept {
				t.Fatal("missing kept marker")
			}
			if code, _ := postJSON(t, ts, http.MethodPost, "/api/kept-uploads/remove", map[string]string{"cwd": cwd, "id": row.ID}, "", nil); code != 200 {
				t.Fatal(code)
			}
		}
		if rows := list(); len(rows) != 0 {
			t.Fatal("retained after removal")
		}
	}
	if data, err := os.ReadFile(original); err != nil || string(data) != "keep" {
		t.Fatal("original changed")
	}
}
