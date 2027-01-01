package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/icehunter/conduit/internal/session"
)

func TestDesktopMediaQueue(t *testing.T) {
	stub := &stubRunner{}
	release := make(chan struct{})
	promoted := make(chan struct{})
	stub.setScript(func(ctx context.Context, req RunRequest, emit func(Event)) error {
		if req.Prompt == "first" {
			select {
			case <-release:
			case <-ctx.Done():
			}
		} else {
			close(promoted)
		}
		return ctx.Err()
	})
	srv, ts := newTestServer(t, Options{Runner: stub})
	defer srv.runCancel()
	id := createSession(t, ts, map[string]string{}, "")
	path := sessionPath(srv.Cwd(), id)
	post := func(endpoint string, body, out any, want int) {
		t.Helper()
		if status, data := postJSON(t, ts, "POST", "/api/sessions/"+id+endpoint, body, "", out); status != want {
			t.Fatalf("%s: %d %s", endpoint, status, data)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	media := mediaList{{Name: "test.png", MediaType: "image/png", Data: base64.StdEncoding.EncodeToString(buf.Bytes())}, {Name: "demo.pdf", MediaType: "application/pdf", Data: base64.StdEncoding.EncodeToString([]byte("%PDF-1.4\n%%EOF"))}}
	for _, bad := range []postMessageRequest{
		{Media: mediaList{{Name: "bad", MediaType: "image/png", Data: media[1].Data}}},
		{Media: mediaList{{Name: "bad", MediaType: "image/png", Data: "!"}}},
		{Content: "/compact", Media: media},
		{Content: "/council ask", Media: media},
	} {
		post("/messages", bad, nil, 400)
	}
	post("/messages", postMessageRequest{Content: "first", Media: media[:1]}, nil, 202)
	var queued queuedPrompt
	post("/queue", postMessageRequest{Media: media}, &queued, 202)
	post("/queue/"+queued.ID+"/move", map[string]string{"action": "steer"}, nil, 409)
	post("/queue/"+queued.ID+"/move", map[string]string{"action": "edit", "content": "/compact"}, nil, 409)
	if msgs, err := session.LoadMessages(path); err != nil || len(msgs) != 1 || len(msgs[0].Content) != 2 || msgs[0].Content[1].Text != "first" {
		t.Fatalf("before promotion: %+v %v", msgs, err)
	}
	close(release)
	select {
	case <-promoted:
	case <-time.After(3 * time.Second):
		t.Fatal("not promoted")
	}
	msgs, err := session.LoadMessages(path)
	if err != nil || len(msgs) != 2 || len(msgs[1].Content) != 2 {
		t.Fatalf("media turn: %+v %v", msgs, err)
	}
	for i, kind := range []string{"image", "document"} {
		block := msgs[1].Content[i]
		if block.Type != kind || block.Source == nil || block.Source.Data != media[i].Data || block.Source.MediaType != media[i].MediaType {
			t.Fatalf("block %d: %+v", i, block)
		}
	}
	rows, err := uploadsFromChat(id, path)
	if err != nil || len(rows) != 3 || rows[2].Name != "demo.pdf" || rows[2].Data != media[1].Data {
		t.Fatalf("uploads: %+v %v", rows, err)
	}
}
