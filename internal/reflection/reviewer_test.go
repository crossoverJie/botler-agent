package reflection

import (
	"context"
	"errors"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/agentrt"
)

type scriptedReviewRuntime struct {
	text string
	err  error
	req  agentrt.Request
}

func (r *scriptedReviewRuntime) Complete(_ context.Context, req agentrt.Request) (*agentrt.Message, error) {
	r.req = req
	if r.err != nil {
		return nil, r.err
	}
	return &agentrt.Message{
		Role:       agentrt.RoleAssistant,
		StopReason: agentrt.StopStop,
		Parts:      []agentrt.Part{{Type: agentrt.PartText, Text: r.text}},
	}, nil
}

func TestParseReviewResponseIsStrict(t *testing.T) {
	valid := `{"candidates":[{"kind":"memory","content":"用户偏好番茄后放。","evidence":"番茄后放","rationale":"保持口味。"}]}`
	got, err := parseReviewResponse(valid, 3)
	if err != nil || len(got) != 1 || got[0].Kind != CandidateMemory {
		t.Fatalf("valid strict response failed: %+v %v", got, err)
	}
	for _, invalid := range []string{
		"```json\n" + valid + "\n```",
		`{"candidates":[],"extra":true}`,
		`{"candidates":[{"kind":"memory","content":"x","evidence":"x","rationale":"x","id":"m1"}]}`,
		`{"candidates":[{"kind":"memory","content":"x","evidence":"x"}]}`,
		`{"candidates":null}`,
		`{"candidates":[]} trailing`,
	} {
		if _, err := parseReviewResponse(invalid, 3); err == nil {
			t.Fatalf("strict parser accepted %q", invalid)
		}
	}
}

func TestRuntimeReviewerUsesNoToolsAndHidesRawError(t *testing.T) {
	rt := &scriptedReviewRuntime{text: `{"candidates":[]}`}
	reviewer := &runtimeReviewer{rt: rt}
	if _, err := reviewer.Review(context.Background(), validSnapshot(), 3); err != nil {
		t.Fatal(err)
	}
	if len(rt.req.Tools) != 0 {
		t.Fatalf("reviewer must not receive tools: %+v", rt.req.Tools)
	}

	rt = &scriptedReviewRuntime{err: errors.New("provider echoed secret snapshot text")}
	reviewer = &runtimeReviewer{rt: rt}
	_, err := reviewer.Review(context.Background(), validSnapshot(), 3)
	if err != errReviewModelFailed {
		t.Fatalf("raw provider error must be sanitized, got %v", err)
	}
}
