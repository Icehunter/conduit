package server

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // register GIF for validation and resizing
	"net/http"
	"strings"

	"github.com/icehunter/conduit/internal/api"
	"github.com/icehunter/conduit/internal/attach"
	_ "golang.org/x/image/webp" // register WebP for validation and resizing
)

type desktopMedia struct {
	Name      string `json:"name"`
	MediaType string `json:"mediaType"`
	Data      string `json:"data"`
	Size      int    `json:"size"`
}

// Pending prompts share an immutable media list across queue snapshots.
type mediaList []desktopMedia

func mediaCommand(prompt string) bool {
	_, compact := compactCommand(prompt)
	return compact || strings.HasPrefix(strings.TrimSpace(prompt), "/council ")
}

func validateMedia(prompt string, files mediaList) error {
	if len(files) == 0 {
		return nil
	}
	if mediaCommand(prompt) {
		return errors.New("images and PDFs require an ordinary message")
	}
	if len(files) > 10 {
		return errors.New("attach at most 10 files")
	}
	total := 0
	for i := range files {
		f := &files[i]
		if f.Name == "" || len(f.Name) > 1024 || strings.ContainsAny(f.Name, "/\\\x00\r\n") {
			return errors.New("invalid attachment name")
		}
		raw, err := base64.StdEncoding.Strict().DecodeString(f.Data)
		if err != nil || len(raw) == 0 || http.DetectContentType(raw) != f.MediaType {
			return errors.New("invalid attachment data or media type")
		}
		total += len(raw)
		if total > 20<<20 {
			return errors.New("images and PDFs cannot exceed 20 MiB total")
		}
		f.Size = len(raw)
		switch f.MediaType {
		case "application/pdf":
			if !bytes.Contains(raw[max(0, len(raw)-1024):], []byte("%%EOF")) {
				return errors.New("incomplete PDF attachment")
			}
		case "image/png", "image/jpeg", "image/gif", "image/webp":
			config, _, err := image.DecodeConfig(bytes.NewReader(raw))
			if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > 40_000_000/config.Height {
				return errors.New("invalid image or larger than 40 megapixels")
			}
			img := &attach.Image{Data: f.Data, MediaType: f.MediaType}
			src, _, err := image.Decode(bytes.NewReader(raw))
			if err != nil {
				return errors.New("invalid image data")
			}
			if err := attach.ResizeDecoded(img, src, len(raw)); err != nil {
				return fmt.Errorf("resize image: %w", err)
			}
			if len(img.Data) > 5<<20 {
				return errors.New("image too large after resizing")
			}
			if img.Data != f.Data {
				f.Data, f.MediaType = img.Data, img.MediaType
				f.Size = decodedSize(img.Data)
			}
		default:
			return errors.New("choose a PNG, JPEG, GIF, WebP or PDF")
		}
	}
	return nil
}

func decodedSize(data string) int {
	return base64.StdEncoding.DecodedLen(len(data)) - len(data) + len(strings.TrimRight(data, "="))
}

func (item queuedPrompt) bytes() int {
	n := len(item.Content)
	if item.Media != nil {
		for _, file := range *item.Media {
			n += len(file.Data) + len(file.Name)
		}
	}
	return n
}

// The session loader reads api.Message. Display names stay on disk only.
type desktopMessage struct {
	api.Message
	MediaNames []string `json:"desktopMediaNames,omitempty"`
}

func (item queuedPrompt) userMessage() desktopMessage {
	msg := desktopMessage{Message: api.Message{Role: "user"}}
	if item.Media != nil {
		for _, file := range *item.Media {
			kind := "image"
			if file.MediaType == "application/pdf" {
				kind = "document"
			}
			msg.MediaNames = append(msg.MediaNames, file.Name)
			msg.Content = append(msg.Content, api.ContentBlock{Type: kind, Source: &api.ImageSource{Type: "base64", MediaType: file.MediaType, Data: file.Data}})
		}
	}
	if item.Content != "" {
		msg.Content = append(msg.Content, api.ContentBlock{Type: "text", Text: item.Content})
	}
	return msg
}
