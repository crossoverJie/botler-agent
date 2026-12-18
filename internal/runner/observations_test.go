package runner

import (
	"encoding/json"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/agentrt"
)

func TestCollectRunObservationsOnlyUsesStructuredRunResults(t *testing.T) {
	messages := []agentrt.Message{
		{Role: agentrt.RoleTool, ToolName: "write", ToolCallID: "w1", Details: json.RawMessage(`{"outcome":"success","exit_code":0}`)},
		{Role: agentrt.RoleTool, ToolName: "run", ToolCallID: "r1", Details: json.RawMessage(`{"outcome":"failure","exit_code":2}`)},
		{Role: agentrt.RoleTool, ToolName: "run", ToolCallID: "r2", Details: json.RawMessage(`{"outcome":"success"}`)},
		{Role: agentrt.RoleTool, ToolName: "run", ToolCallID: "r3", IsError: true, Details: json.RawMessage(`{"outcome":"failure","exit_code":1}`)},
		{Role: agentrt.RoleTool, ToolName: "run", ToolCallID: "r4", Details: json.RawMessage(`{"outcome":"success","exit_code":0}`)},
	}
	got := collectRunObservations(messages)
	if len(got) != 2 {
		t.Fatalf("expected two structured observations, got %+v", got)
	}
	if got[0].ToolCallID != "r1" || got[0].Outcome != "failure" || got[0].ExitCode != 2 {
		t.Fatalf("unexpected first observation: %+v", got[0])
	}
	if got[1].ToolCallID != "r4" || got[1].Outcome != "success" || got[1].ExitCode != 0 {
		t.Fatalf("unexpected second observation: %+v", got[1])
	}
}
