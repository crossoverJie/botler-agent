package tools

import (
	"encoding/json"
	"strings"
	"testing"
)

// v1's execFileSync throws once a script exceeds the 1MB maxBuffer, so the run is a runtime failure
// rather than a silent success on truncated output.
func TestRunScriptExceedingMaxBufferFails(t *testing.T) {
	dir := withRoot(t, "cook")
	script := dir + "/cook/loud.py"
	if err := writeFile(script, "print('x' * (1024 * 1024 + 64))\n"); err != nil {
		t.Fatal(err)
	}
	res := RunScript("cook/loud.py", nil)
	if res.OK {
		t.Fatal("an oversized script must not be reported as success")
	}
	if res.ErrorKind != ErrRuntime {
		t.Fatalf("unexpected error kind %q", res.ErrorKind)
	}
	if res.ExitCode != -1 {
		t.Fatalf("maxBuffer failure must use the -1 sentinel, got %d", res.ExitCode)
	}
	if !strings.Contains(res.Text, "maxBuffer exceeded") {
		t.Fatalf("unexpected text: %q", res.Text)
	}
	args := json.RawMessage(`{"script":"cook/loud.py"}`)
	out, err := (runTool{}).Execute(t.Context(), args)
	if err != nil {
		t.Fatalf("maxBuffer failure must remain a structured tool result: %v", err)
	}
	details := out.Details.(map[string]any)
	if details["outcome"] != "failure" || details["exit_code"] != -1 {
		t.Fatalf("inconsistent maxBuffer observation: %+v", details)
	}
}

// v1 returns stdout untrimmed (only the emptiness test trims).
func TestRunScriptKeepsTrailingNewline(t *testing.T) {
	dir := withRoot(t, "cook")
	if err := writeFile(dir+"/cook/echo.py", "print('hello')\n"); err != nil {
		t.Fatal(err)
	}
	res := RunScript("cook/echo.py", nil)
	if !res.OK {
		t.Fatalf("unexpected failure: %+v", res)
	}
	if res.Text != "hello\n" {
		t.Fatalf("stdout must be returned untrimmed, got %q", res.Text)
	}
}

func TestRunToolReturnsStructuredExitObservation(t *testing.T) {
	dir := withRoot(t, "cook")
	if err := writeFile(dir+"/cook/fail.py", "import sys\nsys.exit(7)\n"); err != nil {
		t.Fatal(err)
	}
	args := json.RawMessage(`{"script":"cook/fail.py"}`)
	res, err := (runTool{}).Execute(t.Context(), args)
	if err != nil {
		t.Fatalf("a started runtime failure must return a tool result, got %v", err)
	}
	details, ok := res.Details.(map[string]any)
	if !ok {
		t.Fatalf("unexpected details type %T", res.Details)
	}
	if details["outcome"] != "failure" || details["exit_code"] != 7 || details["failed"] != true {
		t.Fatalf("unexpected run details: %+v", details)
	}
}
