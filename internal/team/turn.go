package team

import (
	"context"
	"sync"
)

// Turn isolates desktop teams from both the TUI singleton and other chats.
// The owner cancels the parent and waits before releasing turn-scoped tools.
type Turn struct {
	Team    *Team
	Context context.Context
	Workers sync.WaitGroup
	// Wake consumes a message if it starts a parked member.
	Wake       func(Message) (bool, error)
	Checkpoint func(name, answer string, retire bool) error
}

type turnKey struct{}

func NewTurn(ctx context.Context, name string) *Turn {
	t := &Turn{Team: New(name)}
	t.Context = context.WithValue(ctx, turnKey{}, t)
	return t
}

func FromTurn(ctx context.Context) *Turn {
	t, _ := ctx.Value(turnKey{}).(*Turn)
	return t
}
