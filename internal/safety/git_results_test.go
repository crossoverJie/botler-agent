package safety

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCommitIfChangedResultsOutcomes(t *testing.T) {
	root := dataRoot(t, false)
	repo := newRepo(t, root, "cook")
	write(t, repo, "a.json", `{"x":1}`)
	// notes is a plain directory (not a git repo)
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	res := CommitIfChangedResults("agent: test", []string{"cook", "notes"})
	if len(res) != 2 {
		t.Fatalf("unexpected results: %+v", res)
	}
	byProject := map[string]CommitResult{}
	for _, r := range res {
		byProject[r.Project] = r
	}
	if byProject["cook"].Outcome != CommitOutcomeCommitted {
		t.Fatalf("cook outcome = %+v", byProject["cook"])
	}
	if byProject["notes"].Outcome != CommitOutcomeNotGit {
		t.Fatalf("notes outcome = %+v", byProject["notes"])
	}
	// second run with no changes -> no-change
	res = CommitIfChangedResults("agent: test", []string{"cook"})
	if len(res) != 1 || res[0].Outcome != CommitOutcomeNoChange {
		t.Fatalf("second run = %+v", res)
	}
	// git failure: make commit fail via a rejecting pre-commit hook
	hookDir := filepath.Join(repo, ".git", "hooks")
	if err := os.MkdirAll(hookDir, 0o755); err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(hookDir, "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho blocked >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "config", "core.hooksPath", hookDir)
	write(t, repo, "a.json", `{"x":2}`)
	res = CommitIfChangedResults("agent: test", []string{"cook"})
	if len(res) != 1 || !res[0].Failed() || res[0].Err == "" {
		t.Fatalf("expected failed commit result, got %+v", res)
	}
	// old wrapper still works (no return value, no panic)
	CommitIfChanged("agent: test", []string{"cook"})
}
