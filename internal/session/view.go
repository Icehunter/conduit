package session

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"strconv"
)

// PublishResumeView builds a compact, lossless projection from an imported
// original. The server checks its source digest and length under a write lock.
// Later appends stream after this prefix. A reset or rewrite supersedes it.
func PublishResumeView(path string) (int, int, error) {
	if !Remote() {
		return 0, 0, fmt.Errorf("rack configuration required")
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	src := sha256.New()
	msgs, err := parseTranscript(io.TeeReader(f, src))
	if err != nil {
		return 0, 0, err
	}
	size, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, 0, err
	}
	var view bytes.Buffer
	enc := json.NewEncoder(&view)
	for _, m := range msgs {
		raw, e := json.Marshal(m)
		if e != nil {
			return 0, 0, e
		}
		if err = enc.Encode(Entry{Type: "message", Message: raw, ProviderKind: m.ProviderKind, Provider: m.Provider}); err != nil {
			return 0, 0, err
		}
		if view.Len() >= 64<<20 || int64(view.Len()) >= size {
			return len(msgs), 0, nil
		}
	}
	decoded, err := parseTranscript(bytes.NewReader(view.Bytes()))
	if err != nil || !reflect.DeepEqual(decoded, msgs) {
		return len(msgs), 0, fmt.Errorf("resume projection did not round trip")
	}
	q := query(path)
	q.Set("op", "view")
	q.Set("source", fmt.Sprintf("%x", src.Sum(nil)))
	q.Set("covered", strconv.FormatInt(size, 10))
	q.Set("digest", fmt.Sprintf("%x", sha256.Sum256(view.Bytes())))
	raw := view.Bytes()
	if raw == nil {
		raw = []byte{}
	}
	res, err := request(q, raw)
	if err != nil {
		return 0, 0, err
	}
	defer res.Body.Close()
	var n int
	if err = json.NewDecoder(res.Body).Decode(&n); err != nil || n != view.Len() {
		return 0, 0, fmt.Errorf("unconfirmed resume view")
	}
	loaded, err := FromFile(path).LoadMessages()
	if err != nil {
		return 0, 0, err
	}
	if !reflect.DeepEqual(loaded, FilterUnresolvedToolUses(msgs)) {
		return 0, 0, fmt.Errorf("remote history did not round trip")
	}
	return len(msgs), n, nil
}
