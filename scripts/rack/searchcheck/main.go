// Command searchcheck exercises the tool and the TUI without printing transcript text.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/commands"
	"github.com/icehunter/conduit/internal/session"
	"github.com/icehunter/conduit/internal/tools/sessionsearchtool"
)

func main() {
	if err := session.ConfigureRack(); err != nil {
		panic(err)
	}
	if !session.Remote() || len(os.Args) != 4 {
		panic("requires postgresql profile and arguments: project-directory session-id search-term")
	}
	cwd, id, term := os.Args[1], os.Args[2], os.Args[3]
	tl := sessionsearchtool.New()
	for _, tc := range []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"browse", map[string]any{}, "Recent sessions"},
		{"discovery", map[string]any{"query": term}, "[MATCH]"},
		{"scroll", map[string]any{"session_id": id, "around_message_index": 0}, "Session context"},
	} {
		b, err := json.Marshal(tc.params)
		if err != nil {
			panic(err)
		}
		start := time.Now()
		res, err := tl.Execute(context.Background(), b)
		if err != nil || res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, tc.want) {
			panic("failed " + tc.name)
		}
		fmt.Println(tc.name, time.Since(start))
	}
	reg := commands.New()
	commands.RegisterSessionCommands(reg, &commands.SessionState{GetCwd: func() string { return cwd }})
	start := time.Now()
	res, ok := reg.Dispatch("/search " + term)
	if !ok || res.Type != "search-panel" {
		panic("picker search failed")
	}
	fmt.Println("picker", time.Since(start), "matches", strings.Count(res.Text, "\n")+1)
}
