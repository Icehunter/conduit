package server

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/icehunter/conduit/internal/session"
	"github.com/icehunter/conduit/internal/settings"
)

type desktopUpload struct {
	MediaType string `json:"mediaType,omitempty"`
	Data      string `json:"data,omitempty"`
	ID        string `json:"id"`
	SessionID string `json:"sessionId"`
	Name      string `json:"name"`
	Text      string `json:"text"`
	Size      int    `json:"size"`
	Kept      bool   `json:"kept"`
}

// Match the UTF-8 payloads in attachments.ts. Treat names as display text only.
// Never extract from hidden messages, assistant replies or tool results.
var uploadName = regexp.MustCompile(`^\n\n<file_content path=("(?:[^"\\]|\\.)*")>\n`)

const uploadEnd = "\n</file_content>"

func uploadsFromChat(id, path string) ([]desktopUpload, error) {
	rows, err := readTranscript(path)
	if err != nil {
		return nil, err
	}
	var out []desktopUpload
	for _, row := range rows {
		if row.Role != "user" {
			continue
		}
		for _, f := range row.Media {
			key := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%s:%s", id, len(out), f.Name, f.Data))))
			out = append(out, desktopUpload{ID: key, SessionID: id, Name: f.Name, Data: f.Data, MediaType: f.MediaType, Size: f.Size})
		}
		rest := row.Content
		for {
			i := strings.Index(rest, "\n\n<file_content path=")
			if i < 0 {
				break
			}
			header := uploadName.FindStringSubmatch(rest[i:])
			rest = rest[i+2:]
			if header == nil {
				continue
			}
			var name string
			if json.Unmarshal([]byte(header[1]), &name) != nil {
				continue
			}
			body := rest[len(header[0])-2:]
			for start := 0; ; {
				end := strings.Index(body[start:], uploadEnd)
				if end < 0 {
					break
				}
				end += start
				start = end + len(uploadEnd)
				if start != len(body) && !uploadName.MatchString(body[start:]) {
					continue
				}
				text := body[:end]
				key := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%s:%s", id, len(out), header[1], text))))
				out = append(out, desktopUpload{ID: key, SessionID: id, Name: name, Text: text, Size: len(text)})
				rest = body[start:]
				break
			}
		}
	}
	return out, nil
}

func uploadsDir(cwd string) string {
	return filepath.Join(settings.ConduitDir(), "kept-uploads", fmt.Sprintf("%x", sha256.Sum256([]byte(cwd))))
}

func keepUploads(cwd, id, path string) error {
	uploads, err := uploadsFromChat(id, path)
	if err != nil || len(uploads) == 0 {
		return err
	}
	dir := uploadsDir(cwd)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	for _, upload := range uploads {
		upload.Kept = true
		if err := saveUpload(dir, upload); err != nil {
			return err
		}
	}
	return nil
}

func saveUpload(dir string, upload desktopUpload) error {
	f, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(upload)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, upload.ID+".json"))
}

var uploadFilename = regexp.MustCompile(`^[0-9a-f]{64}\.json$`)

func (s *Server) handleUploads(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cwd, err := s.projectDir(r.URL.Query().Get("cwd"))
	if err != nil || r.URL.Query().Get("cwd") == "" {
		writeError(w, 400, "invalid_request", "Choose a project.")
		return
	}
	out := []desktopUpload{}
	dir := uploadsDir(cwd)
	files, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		writeError(w, 500, "history", "Could not list saved uploads.")
		return
	}
	for _, file := range files {
		if !file.Type().IsRegular() || !uploadFilename.MatchString(file.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, file.Name()))
		if os.IsNotExist(err) {
			continue
		}
		var upload desktopUpload
		if err != nil || json.Unmarshal(data, &upload) != nil || upload.ID+".json" != file.Name() {
			writeError(w, 500, "history", "Could not read saved uploads.")
			return
		}
		out = append(out, upload)
	}
	metas, err := session.List(cwd)
	if err != nil {
		writeError(w, 500, "history", "Could not list project chats.")
		return
	}
	for _, meta := range metas {
		if r.Context().Err() != nil {
			return
		}
		if !validSessionID(meta.ID) {
			continue
		}
		rows, err := uploadsFromChat(meta.ID, meta.FilePath)
		if err != nil {
			writeError(w, 500, "history", "Could not read chat uploads.")
			return
		}
		out = append(out, rows...)
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleRemoveUpload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Cwd string `json:"cwd"`
		ID  string `json:"id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	cwd, err := s.projectDir(req.Cwd)
	if err != nil || req.Cwd == "" || !uploadFilename.MatchString(req.ID+".json") {
		writeError(w, 400, "invalid_request", "Choose a saved upload.")
		return
	}
	if err := os.Remove(filepath.Join(uploadsDir(cwd), req.ID+".json")); err != nil {
		if os.IsNotExist(err) {
			writeError(w, 404, "not_found", "Saved upload not found.")
			return
		}
		writeError(w, 500, "history", "Could not remove saved upload.")
		return
	}
	writeJSON(w, 200, map[string]bool{"removed": true})
}
