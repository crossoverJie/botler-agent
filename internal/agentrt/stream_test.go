package agentrt

import (
	"context"
	"errors"
	"testing"
)

type streamingTestRuntime struct {
	deltas []string
	msg    *Message
	block  bool
	start  chan struct{}
}

func (r *streamingTestRuntime) Complete(ctx context.Context, req Request) (*Message, error) {
	return r.CompleteStream(ctx, req, nil)
}

func (r *streamingTestRuntime) CompleteStream(ctx context.Context, req Request, onDelta DeltaFunc) (*Message, error) {
	if r.block {
		if r.start != nil {
			close(r.start)
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if onDelta != nil {
		for _, delta := range r.deltas {
			onDelta(delta)
		}
	}
	if r.msg != nil {
		return r.msg, nil
	}
	return &Message{Role: RoleAssistant, StopReason: StopStop}, nil
}

func TestLoopForwardsVisibleTextDeltas(t *testing.T) {
	rt := &streamingTestRuntime{
		deltas: []string{"hel", "lo"},
		msg: &Message{
			Role:       RoleAssistant,
			Parts:      []Part{{Type: PartText, Text: "hello"}},
			StopReason: StopStop,
		},
	}
	var got string
	result, err := (&Loop{Runtime: rt}).Run(context.Background(), RunInput{
		UserText:    "hi",
		OnTextDelta: func(delta string) { got += delta },
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello" {
		t.Fatalf("deltas = %q, want hello", got)
	}
	if len(result.Messages) != 2 || result.Messages[1].Text() != "hello" {
		t.Fatalf("unexpected messages: %+v", result.Messages)
	}
}

func TestLoopCancellationIsReturnedAsContextError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	rt := &streamingTestRuntime{block: true, start: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		_, err := (&Loop{Runtime: rt}).Run(ctx, RunInput{UserText: "hi"})
		done <- err
	}()
	<-rt.start
	cancel()
	err := <-done
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error = %v, want context.Canceled", err)
	}
}

type completeOnlyRuntime struct{ text string }

func (r completeOnlyRuntime) Complete(context.Context, Request) (*Message, error) {
	return &Message{Role: RoleAssistant, Parts: []Part{{Type: PartText, Text: r.text}}, StopReason: StopStop}, nil
}

func TestCompleteStreamFallsBackToFinalText(t *testing.T) {
	var got string
	msg, err := CompleteStream(context.Background(), completeOnlyRuntime{text: "whole reply"}, Request{}, func(delta string) {
		got += delta
	})
	if err != nil {
		t.Fatal(err)
	}
	if msg.Text() != "whole reply" || got != "whole reply" {
		t.Fatalf("message=%q deltas=%q", msg.Text(), got)
	}
}
