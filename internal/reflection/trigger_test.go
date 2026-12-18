package reflection

import (
	"testing"

	"github.com/crossoverJie/botler-agent/internal/runner"
)

func TestUserCorrectionIsConservative(t *testing.T) {
	for _, text := range []string{
		"不是这样，应该是按日期排序",
		"不对，应该按日期排序",
		"你理解错了，我说的是另一份文件",
		"That's not what I meant",
		"No, I meant the other project",
	} {
		if !IsUserCorrection(text) {
			t.Fatalf("expected correction trigger for %q", text)
		}
	}
	for _, text := range []string{
		"请把金额改成 100",
		"帮我记一笔账",
		"this is a normal request",
		"I meant to ask earlier",
		"这个结果不对",
		"Please fix this bug",
	} {
		if IsUserCorrection(text) {
			t.Fatalf("ordinary request must not trigger: %q", text)
		}
	}
}

func TestRunFailedThenSucceededUsesOrderedStructuredOutcomes(t *testing.T) {
	if !RunFailedThenSucceeded([]runner.RunObservation{
		{Outcome: "failure", ExitCode: 2},
		{Outcome: "success", ExitCode: 0},
	}) {
		t.Fatal("failure followed by success must trigger")
	}
	if RunFailedThenSucceeded([]runner.RunObservation{
		{Outcome: "success", ExitCode: 0},
		{Outcome: "failure", ExitCode: 1},
	}) {
		t.Fatal("success followed by failure must not trigger")
	}
	if RunFailedThenSucceeded([]runner.RunObservation{{Outcome: "failure", ExitCode: 1}}) {
		t.Fatal("a failure without a later success must not trigger")
	}
}
