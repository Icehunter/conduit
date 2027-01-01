package session

import (
	"path/filepath"
	"testing"
)

func TestResumeExcludesSidechains(t *testing.T) {
	const prompt = `{"uuid":"prompt","type":"user","message":{"role":"user","content":"start"}}`
	const side = `{"uuid":"child","parentUuid":"prompt","type":"assistant","isSidechain":true,"message":{"role":"assistant","content":"hidden"}}`
	const answer = `{"uuid":"end","parentUuid":"child","type":"assistant","message":{"role":"assistant","content":"done"}}`
	for _, tc := range []struct {
		name string
		rows []string
		want string
	}{
		{"only sidechain", []string{side}, ""},
		{"legacy", []string{`{"type":"message","isSidechain":true,"message":{"role":"user","content":"hidden"}}`}, ""},
		{"bridge hidden ancestor", []string{prompt, side, answer}, "start,done"},
		{"ignore trailing child", []string{prompt, side}, "start"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "history.jsonl")
			writeJSONL(t, path, tc.rows...)
			msgs, err := LoadMessages(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := msgTexts(msgs); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
