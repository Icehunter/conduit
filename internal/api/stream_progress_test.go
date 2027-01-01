package api

import (
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type progressTransport struct{ anthropicMessagesTransport }

func (progressTransport) StreamMessage(context.Context, *Client, *MessageRequest) (*Stream, error) {
	const frame = "event: content_block_delta\ndata: {\"type\":\"content_block_delta\"}\n\n"
	return NewStreamFromReader(io.NopCloser(strings.NewReader(strings.Repeat(frame, 3)))), nil
}

func TestStreamProgressResetsTimeoutUntilClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := WithStreamProgressTimeout(t.Context(), time.Minute)
		defer cancel()
		client := &Client{transport: progressTransport{}}
		stream, err := client.StreamMessage(ctx, &MessageRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for range 3 {
			<-time.After(45 * time.Second)
			if _, err := stream.Next(); err != nil {
				t.Fatal(err)
			}
			if ctx.Err() != nil {
				t.Fatalf("active stream canceled: %v", context.Cause(ctx))
			}
		}
		if err := stream.Close(); err != nil {
			t.Fatal(err)
		}
		<-time.After(2 * time.Minute)
		if ctx.Err() != nil {
			t.Fatalf("timeout during tool wait: %v", context.Cause(ctx))
		}
	})
}
