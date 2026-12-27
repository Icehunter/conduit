// Command probe verifies native session loading in a separate process.
// It prints only message counts and digests. No transcript is written.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/icehunter/conduit/internal/session"
	"os"
	"path/filepath"
	"time"
)

func main() {
	if err := session.ConfigureRack(); err != nil {
		panic(err)
	}
	if len(os.Args) != 3 {
		panic("supply project directory and session ID")
	}
	start := time.Now()
	var entries []session.SessionMeta
	if session.Remote() {
		var err error
		entries, err = session.List(os.Args[1])
		if err != nil {
			panic(err)
		}
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			panic(err)
		}
		entries = []session.SessionMeta{{ID: os.Args[2], FilePath: filepath.Join(session.ProjectDir(os.Args[1], home), os.Args[2]+".jsonl")}}
	}
	for _, entry := range entries {
		if entry.ID != os.Args[2] {
			continue
		}
		sess, err := session.ImportForWrite(os.Args[1], entry.FilePath)
		if err != nil {
			panic(err)
		}
		msgs, err := sess.LoadMessages()
		if err != nil {
			panic(err)
		}
		hash := sha256.New()
		for _, m := range msgs {
			if err = json.NewEncoder(hash).Encode(m); err != nil {
				panic(err)
			}
		}
		fmt.Printf("remote=%t entries=%d messages=%d sha256=%x elapsed=%v\n", session.Remote(), len(entries), len(msgs), hash.Sum(nil), time.Since(start))
		return
	}
	panic("missing session")
}
