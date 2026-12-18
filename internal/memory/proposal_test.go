package memory

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/identity"
)

func addEntry(t *testing.T, acc Access, content string) string {
	t.Helper()
	res, err := ApplyDirect(acc, ToolArgs{Scope: "global", Operations: []Operation{{Action: "add", Content: content}}})
	if err != nil {
		t.Fatalf("add entry: %v", err)
	}
	return res.IDs[0]
}

func readEntry(t *testing.T, acc Access, id string) Entry {
	t.Helper()
	res, err := Query(acc, ToolArgs{Scope: "global", Operations: []Operation{{Action: "read", ID: id}}})
	if err != nil {
		t.Fatalf("read entry: %v", err)
	}
	return res.Entries[0]
}

func setProposalClock(t *testing.T, id string, created, expires int64) {
	t.Helper()
	cfg := config.C()
	p, err := loadProposalByID(id, cfg)
	if err != nil {
		t.Fatalf("load proposal: %v", err)
	}
	p.CreatedAt = created
	p.ExpiresAt = expires
	if err := saveProposalLocked(p, cfg); err != nil {
		t.Fatalf("save proposal: %v", err)
	}
}

func TestMemoryProposalAddPatchRemoveLifecycle(t *testing.T) {
	setupMemoryConfig(t)
	acc := privateAccess()

	id := addEntry(t, acc, "喜欢简洁回复")

	// patch proposal
	v := 1
	pPatch, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "patch", ID: id, Version: &v, Content: "喜欢详细回复"}, "update preference")
	if err != nil {
		t.Fatalf("submit patch: %v", err)
	}
	if pPatch.State != ProposalPending || pPatch.Kind != ProposalKindMemoryChange {
		t.Fatalf("unexpected proposal: %+v", pPatch)
	}
	// not applied yet
	if got := readEntry(t, acc, id).Content; got != "喜欢简洁回复" {
		t.Fatalf("pending proposal must not change target, got %q", got)
	}

	page, err := ListPendingProposals(acc, "", 20)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != pPatch.ID {
		t.Fatalf("pending list = %+v err=%v", page, err)
	}
	shown, err := ShowProposal(acc, pPatch.ID)
	if err != nil || shown.Payload.Operation.Content != "喜欢详细回复" {
		t.Fatalf("show = %+v err=%v", shown, err)
	}

	res, err := ApproveProposal(acc, pPatch.ID)
	if err != nil || !res.Applied {
		t.Fatalf("approve patch = %+v err=%v", res, err)
	}
	e := readEntry(t, acc, id)
	if e.Content != "喜欢详细回复" || e.Version != 2 || e.AppliedProposalID != pPatch.ID {
		t.Fatalf("patched entry = %+v", e)
	}
	if res.Proposal.State != ProposalApplied || res.Proposal.Decision == nil || res.Proposal.Decision.AppliedVersion != 2 {
		t.Fatalf("proposal decision = %+v", res.Proposal)
	}

	// add proposal
	pAdd, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "add", Content: "新事实"}, "")
	if err != nil {
		t.Fatalf("submit add: %v", err)
	}
	res, err = ApproveProposal(acc, pAdd.ID)
	if err != nil || !res.Applied {
		t.Fatalf("approve add = %+v err=%v", res, err)
	}
	list, _ := Query(acc, ToolArgs{Scope: "global", Operations: []Operation{{Action: "list"}}})
	var added Entry
	found := false
	for _, e := range list.Entries {
		if e.Content == "新事实" {
			added = e
			found = true
		}
	}
	if !found || added.AppliedProposalID != pAdd.ID || added.Version != 1 {
		t.Fatalf("added entry = %+v", added)
	}

	// remove proposal
	v2 := added.Version
	pRem, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "remove", ID: added.ID, Version: &v2}, "")
	if err != nil {
		t.Fatalf("submit remove: %v", err)
	}
	res, err = ApproveProposal(acc, pRem.ID)
	if err != nil || !res.Applied {
		t.Fatalf("approve remove = %+v err=%v", res, err)
	}
	doc, err := readDoc(Namespace{Scope: ScopeGlobal, Owner: "telegram:7"}, config.C())
	if err != nil {
		t.Fatalf("read doc: %v", err)
	}
	if findEntryIndex(doc, added.ID) != -1 {
		t.Fatal("removed entry still present")
	}
	if _, ok := tombstoneWithProposal(doc, pRem.ID); !ok {
		t.Fatalf("remove must leave a tombstone carrying the proposal id: %+v", doc.Tombstones)
	}

	// reject flow
	pRej, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "add", Content: "待拒绝事实"}, "")
	if err != nil {
		t.Fatalf("submit reject: %v", err)
	}
	rej, err := RejectProposal(acc, pRej.ID, "不需要\n这条")
	if err != nil || rej.State != ProposalRejected {
		t.Fatalf("reject = %+v err=%v", rej, err)
	}
	if rej.Decision == nil || rej.Decision.Reason != "不需要 这条" {
		t.Fatalf("reject reason not normalized: %+v", rej.Decision)
	}
	if _, err := ApproveProposal(acc, pRej.ID); err == nil {
		t.Fatal("rejected proposal must not be approvable")
	}
	page, _ = ListPendingProposals(acc, "", 20)
	if len(page.Items) != 0 {
		t.Fatalf("pending should be empty: %+v", page.Items)
	}
}

func TestProposalStaleVersionAndDeletedTarget(t *testing.T) {
	setupMemoryConfig(t)
	acc := privateAccess()
	id := addEntry(t, acc, "原始内容")

	// version conflict
	v := 1
	p1, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "patch", ID: id, Version: &v, Content: "提案内容"}, "")
	if err != nil {
		t.Fatalf("submit patch: %v", err)
	}
	if _, err := ApplyDirect(acc, ToolArgs{Scope: "global", Operations: []Operation{{Action: "patch", ID: id, Version: &v, Content: "并发修改"}}}); err != nil {
		t.Fatalf("concurrent patch: %v", err)
	}
	res, err := ApproveProposal(acc, p1.ID)
	if err != nil || !res.Stale || res.Proposal.State != ProposalStale {
		t.Fatalf("version conflict must become stale: %+v err=%v", res, err)
	}
	if got := readEntry(t, acc, id).Content; got != "并发修改" {
		t.Fatalf("stale proposal must not overwrite target, got %q", got)
	}

	// remove target already deleted
	v2 := 2
	p2, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "remove", ID: id, Version: &v2}, "")
	if err != nil {
		t.Fatalf("submit remove: %v", err)
	}
	if _, err := ApplyDirect(acc, ToolArgs{Scope: "global", Operations: []Operation{{Action: "remove", ID: id, Version: &v2}}}); err != nil {
		t.Fatalf("delete target: %v", err)
	}
	res, err = ApproveProposal(acc, p2.ID)
	if err != nil || !res.Stale {
		t.Fatalf("deleted target must become stale: %+v err=%v", res, err)
	}

	// tombstone blocks re-add approval (proposal stays pending)
	target := "已删除事实"
	entry := addEntry(t, acc, target)
	v3 := 1
	_, _ = ApplyDirect(acc, ToolArgs{Scope: "global", Operations: []Operation{{Action: "remove", ID: entry, Version: &v3}}})
	pAdd, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "add", Content: target}, "")
	if err != nil {
		// submission may already refuse a tombstoned add; either path is acceptable as long as
		// the fact cannot be resurrected.
		return
	}
	if _, err := ApproveProposal(acc, pAdd.ID); err == nil {
		t.Fatal("approval must not bypass a tombstone")
	}
}

func TestProposalBudgetExpiryAndApplyingIsTerminal(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	cfg.MemoryGlobalMaxChars = 10
	cfg.MemoryPrincipalAliases = map[string]string{"telegram:7": "owner"}
	acc := privateAccess()

	if _, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "add", Content: "这是一条超过十个字符的记忆"}, ""); !IsBudgetError(err) {
		t.Fatalf("over-budget proposal must be rejected: %v", err)
	}

	cfg.MemoryGlobalMaxChars = 200
	p, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "add", Content: "会过期的事实"}, "")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	setProposalClock(t, p.ID, time.Now().Add(-2*time.Hour).UnixMilli(), time.Now().Add(-time.Hour).UnixMilli())
	page, err := ListPendingProposals(acc, "", 20)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("expired proposal must leave pending list: %+v err=%v", page, err)
	}
	shown, err := ShowProposal(acc, p.ID)
	if err != nil || shown.State != ProposalExpired {
		t.Fatalf("expired proposal should stay viewable: %+v err=%v", shown, err)
	}
	if _, err := ApproveProposal(acc, p.ID); err == nil {
		t.Fatal("expired proposal must not be approvable")
	}

	// applying cannot be rejected or expired
	p2, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "add", Content: "执行中的提案"}, "")
	if err != nil {
		t.Fatalf("submit p2: %v", err)
	}
	p2.State = ProposalApplying
	acc2 := acc
	acc2.WriteAllowed = true
	intent, err := buildApplyIntent(p2, acc2, time.Now().UnixMilli())
	if err != nil {
		t.Fatalf("intent: %v", err)
	}
	p2.ApplyIntent = &intent
	p2.ExpiresAt = time.Now().Add(-time.Hour).UnixMilli()
	if err := saveProposalLocked(p2, cfg); err != nil {
		t.Fatalf("save applying: %v", err)
	}
	// An applying proposal cannot be rejected or expired: the next locked operation resolves the
	// in-flight apply (applied here) instead of ending it as rejected/expired.
	if _, err := RejectProposal(acc, p2.ID, ""); err == nil {
		// It may return not-found because recovery already marked it applied; either way it must
		// not be rejected.
	}
	final, err := loadProposalByID(p2.ID, cfg)
	if err != nil {
		t.Fatalf("reload p2: %v", err)
	}
	if final.State != ProposalApplied {
		t.Fatalf("applying proposal must resolve to applied, got %s", final.State)
	}
}

func TestProposalCrashRecovery(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	acc := privateAccess()
	acc.WriteAllowed = true

	// Case 1: crash after intent, before target write.
	p, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "add", Content: "崩溃恢复事实"}, "")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	p.State = ProposalApplying
	intent, _ := buildApplyIntent(p, acc, time.Now().UnixMilli())
	p.ApplyIntent = &intent
	if err := saveProposalLocked(p, cfg); err != nil {
		t.Fatalf("save applying: %v", err)
	}
	release, err := lockMemory(cfg)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	release()
	recovered, err := loadProposalByID(p.ID, cfg)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if recovered.State != ProposalApplied {
		t.Fatalf("recovery should apply after intent: %+v", recovered)
	}
	list, _ := Query(acc, ToolArgs{Scope: "global", Operations: []Operation{{Action: "list"}}})
	if len(list.Entries) != 1 || list.Entries[0].Content != "崩溃恢复事实" {
		t.Fatalf("recovered entry = %+v", list.Entries)
	}

	// Case 2: crash after target write, before proposal marked applied. Recovery must not duplicate.
	entryID := list.Entries[0].ID
	v := 1
	p2, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "patch", ID: entryID, Version: &v, Content: "崩溃恢复修改"}, "")
	if err != nil {
		t.Fatalf("submit p2: %v", err)
	}
	ns := Namespace{Scope: ScopeGlobal, Owner: "telegram:7"}
	doc, _, _ := loadDocFile(namespaceFile(ns, cfg), ns)
	for i := range doc.Entries {
		if doc.Entries[i].ID == entryID {
			doc.Entries[i].Content = "崩溃恢复修改"
			doc.Entries[i].Version = 2
			doc.Entries[i].AppliedProposalID = p2.ID
		}
	}
	if err := saveDocFile(namespaceFile(ns, cfg), doc); err != nil {
		t.Fatalf("simulate target write: %v", err)
	}
	p2.State = ProposalApplying
	intent2, _ := buildApplyIntent(p2, acc, time.Now().UnixMilli())
	p2.ApplyIntent = &intent2
	if err := saveProposalLocked(p2, cfg); err != nil {
		t.Fatalf("save applying p2: %v", err)
	}
	release, _ = lockMemory(cfg)
	release()
	recovered2, _ := loadProposalByID(p2.ID, cfg)
	if recovered2.State != ProposalApplied {
		t.Fatalf("recovery should see applied marker: %+v", recovered2)
	}
	got := readEntry(t, acc, entryID)
	if got.Version != 2 || got.Content != "崩溃恢复修改" {
		t.Fatalf("recovery duplicated apply: %+v", got)
	}

	// Case 3: target changed without marker -> stale.
	v2 := 2
	p3, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "patch", ID: entryID, Version: &v2, Content: "不会应用"}, "")
	if err != nil {
		t.Fatalf("submit p3: %v", err)
	}
	if _, err := ApplyDirect(acc, ToolArgs{Scope: "global", Operations: []Operation{{Action: "patch", ID: entryID, Version: &v2, Content: "再次修改"}}}); err != nil {
		t.Fatalf("concurrent change: %v", err)
	}
	p3.State = ProposalApplying
	intent3, _ := buildApplyIntent(p3, acc, time.Now().UnixMilli())
	p3.ApplyIntent = &intent3
	if err := saveProposalLocked(p3, cfg); err != nil {
		t.Fatalf("save applying p3: %v", err)
	}
	release, _ = lockMemory(cfg)
	release()
	recovered3, _ := loadProposalByID(p3.ID, cfg)
	if recovered3.State != ProposalStale {
		t.Fatalf("mismatched apply intent must become stale: %+v", recovered3)
	}
}

func TestConcurrentApprovals(t *testing.T) {
	setupMemoryConfig(t)
	acc := privateAccess()

	p, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "add", Content: "并发审批事实"}, "")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	var wg sync.WaitGroup
	results := make([]ApproveResult, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = ApproveProposal(acc, p.ID)
		}(i)
	}
	wg.Wait()
	for i := 0; i < 2; i++ {
		if errs[i] != nil || !results[i].Applied {
			t.Fatalf("approval %d = %+v err=%v", i, results[i], errs[i])
		}
	}
	list, _ := Query(acc, ToolArgs{Scope: "global", Operations: []Operation{{Action: "list"}}})
	count := 0
	for _, e := range list.Entries {
		if e.Content == "并发审批事实" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("concurrent approval applied %d times, want 1", count)
	}

	// two different proposals competing for the same version
	id := list.Entries[0].ID
	v := 1
	pA, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "patch", ID: id, Version: &v, Content: "方案A"}, "")
	if err != nil {
		t.Fatalf("submit A: %v", err)
	}
	pB, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "patch", ID: id, Version: &v, Content: "方案B"}, "")
	if err != nil {
		t.Fatalf("submit B: %v", err)
	}
	var wg2 sync.WaitGroup
	var resA, resB ApproveResult
	var errA, errB error
	wg2.Add(2)
	go func() { defer wg2.Done(); resA, errA = ApproveProposal(acc, pA.ID) }()
	go func() { defer wg2.Done(); resB, errB = ApproveProposal(acc, pB.ID) }()
	wg2.Wait()
	if errA != nil || errB != nil {
		t.Fatalf("competing approvals errored: %v / %v", errA, errB)
	}
	applied, stale := 0, 0
	for _, r := range []ApproveResult{resA, resB} {
		if r.Applied {
			applied++
		}
		if r.Stale {
			stale++
		}
	}
	if applied != 1 || stale != 1 {
		t.Fatalf("competing proposals applied=%d stale=%d, want 1/1", applied, stale)
	}
}

func TestProposalAuthorization(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	cfg.MemoryGroupWrite = true

	group := Access{Identity: identity.Identity{Channel: "telegram", ConversationID: "-100", PrincipalID: "7", IsGroup: true}, WriteAllowed: true}
	otherGroup := Access{Identity: identity.Identity{Channel: "telegram", ConversationID: "-200", PrincipalID: "8", IsGroup: true}, WriteAllowed: true}
	priv := Access{Identity: identity.Identity{Channel: "telegram", ConversationID: "42", PrincipalID: "9"}, WriteAllowed: true}

	p, err := SubmitMemoryChangeProposal(group, ProposalSourceOperatorCommand, ScopePersonal, strp(""), Operation{Action: "add", Content: "群聊记忆"}, "")
	if err != nil {
		t.Fatalf("group submit: %v", err)
	}
	if _, err := ShowProposal(otherGroup, p.ID); err == nil {
		t.Fatal("another group must not see the proposal")
	}
	if _, err := ApproveProposal(priv, p.ID); err == nil {
		t.Fatal("a private user must not see a group proposal")
	}
	if _, err := ApproveProposal(group, p.ID); err != nil {
		t.Fatalf("own group approve: %v", err)
	}

	// scheduler has no management access
	sched := Access{Identity: identity.Identity{Channel: "scheduler", PrincipalID: "sched"}}
	if page, err := ListPendingProposals(sched, "", 20); err != nil || len(page.Items) != 0 {
		t.Fatalf("scheduler list = %+v err=%v", page, err)
	}
	if _, err := ApproveProposal(sched, p.ID); err == nil {
		t.Fatal("scheduler must not approve")
	}

	// project lesson proposals: group cannot, private owner can
	lesson, err := SubmitProjectLessonProposal("cook", "番茄要最后放\n", "")
	if err != nil {
		t.Fatalf("submit lesson: %v", err)
	}
	if _, err := ApproveProposal(group, lesson.ID); err == nil {
		t.Fatal("group must not approve project lesson proposals")
	}
	if _, err := ApproveProposal(priv, lesson.ID); err != nil {
		t.Fatalf("private user should approve project lesson: %v", err)
	}

	// reflection shared-scope proposals bind to the originating owner
	a := Access{Identity: identity.Identity{Channel: "telegram", ConversationID: "1", PrincipalID: "100"}}
	b := Access{Identity: identity.Identity{Channel: "telegram", ConversationID: "2", PrincipalID: "200"}}
	rp, err := SubmitMemoryChangeProposal(a, ProposalSourceReflection, ScopeProject, strp("cook"),
		Operation{Action: "add", Content: "反思项目事实"}, "")
	if err != nil {
		t.Fatalf("submit reflection: %v", err)
	}
	if _, err := ApproveProposal(b, rp.ID); err == nil {
		t.Fatal("another principal must not approve a reflection proposal")
	}
	if _, err := ApproveProposal(a, rp.ID); err != nil {
		t.Fatalf("origin owner approve: %v", err)
	}
}

func TestProjectLessonNormalizationAndFlow(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	acc := privateAccess()

	// normalization
	got, err := normalizeLessonMarkdown("  标题  \r\n\r\n\t- 缩进保留  \r\n\r\n\r\n")
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	want := "  标题\n\n\t- 缩进保留\n"
	if got != want {
		t.Fatalf("normalize = %q, want %q", got, want)
	}

	// invalid inputs
	for _, bad := range []string{"a\x00b", "a\x01b", "<memory-context>x</memory-context>", "<project-lessons>"} {
		if _, err := SubmitProjectLessonProposal("cook", bad, ""); err == nil {
			t.Fatalf("bad lesson input %q accepted", bad)
		}
	}
	tooBig := strings.Repeat("a", 32*1024+1)
	if _, err := SubmitProjectLessonProposal("cook", tooBig, ""); err == nil {
		t.Fatal("over 32KiB input accepted")
	}
	cfg.ProjectLessonsMaxChars = 20
	if _, err := SubmitProjectLessonProposal("cook", strings.Repeat("字", 21), ""); !IsBudgetError(err) {
		t.Fatalf("over-budget lesson: %v", err)
	}
	cfg.ProjectLessonsMaxChars = 800
	if _, err := SubmitProjectLessonProposal("cook", "x", strings.Repeat("理", 201)); err == nil {
		t.Fatal("overlong reason accepted")
	}

	// CLI submission via stdin
	p1, err := ProposeLessonCLI([]string{"cook", "--reason", "add\nfirst rule"}, strings.NewReader("番茄要最后放\r\n"))
	if err != nil {
		t.Fatalf("propose lesson: %v", err)
	}
	if p1.Reason != "add first rule" {
		t.Fatalf("reason not normalized: %q", p1.Reason)
	}
	if block := BuildProjectLessonsBlock([]string{"cook"}, cfg); block != "" {
		t.Fatalf("pending lesson must not be injected: %q", block)
	}
	res, err := ApproveProposal(acc, p1.ID)
	if err != nil || !res.Applied {
		t.Fatalf("approve lesson = %+v err=%v", res, err)
	}
	content, exists, err := readManagedLesson("cook", cfg)
	if err != nil || !exists || content != "番茄要最后放\n" {
		t.Fatalf("managed lesson = %q exists=%v err=%v", content, exists, err)
	}
	meta, err := readLessonMeta("cook", cfg)
	if err != nil || meta.ProposalID != p1.ID || meta.SHA256 != p1.Payload.ContentSHA256 || meta.OldSHA256 != sha256Hex("") || meta.OldExists {
		t.Fatalf("lesson meta = %+v err=%v", meta, err)
	}
	if block := BuildProjectLessonsBlock([]string{"cook"}, cfg); !strings.Contains(block, "番茄要最后放") {
		t.Fatalf("approved lesson not injected: %q", block)
	}

	// second lesson appends to the current managed document
	p2, err := SubmitProjectLessonProposal("cook", "少放盐\n", "")
	if err != nil {
		t.Fatalf("submit second lesson: %v", err)
	}
	if p2.Payload.Content != "番茄要最后放\n少放盐\n" {
		t.Fatalf("merged candidate = %q", p2.Payload.Content)
	}

	// manual edit invalidates the pending base
	if err := os.WriteFile(lessonPath("cook", cfg), []byte("手工修改\n"), 0o600); err != nil {
		t.Fatalf("manual edit: %v", err)
	}
	res, err = ApproveProposal(acc, p2.ID)
	if err != nil || !res.Stale {
		t.Fatalf("stale lesson = %+v err=%v", res, err)
	}
	content, _, _ = readManagedLesson("cook", cfg)
	if content != "手工修改\n" {
		t.Fatalf("stale proposal modified manual file: %q", content)
	}
	if block := BuildProjectLessonsBlock([]string{"cook"}, cfg); !strings.Contains(block, "手工修改") || strings.Contains(block, "少放盐") {
		t.Fatalf("stale candidate leaked into injection: %q", block)
	}
}

func TestReflectionMemorySubmissionSkipsExistingAndTombstonedContent(t *testing.T) {
	setupMemoryConfig(t)
	acc := privateAccess()

	if _, err := ApplyDirect(acc, ToolArgs{
		Scope:      "personal",
		Operations: []Operation{{Action: "add", Content: "existing fact"}},
	}); err != nil {
		t.Fatal(err)
	}
	p, created, err := SubmitReflectionMemoryProposal(acc, ScopePersonal, nil, "existing fact", "reflection", "task-1")
	if err != nil || created || p != nil {
		t.Fatalf("existing fact must be skipped: p=%+v created=%v err=%v", p, created, err)
	}

	added, err := ApplyDirect(acc, ToolArgs{
		Scope:      "personal",
		Operations: []Operation{{Action: "add", Content: "deleted fact"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	version := added.Versions[0]
	if _, err := ApplyDirect(acc, ToolArgs{
		Scope: "personal",
		Operations: []Operation{{
			Action: "remove", ID: added.IDs[0], Version: &version,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	p, created, err = SubmitReflectionMemoryProposal(acc, ScopePersonal, nil, "deleted fact", "reflection", "task-2")
	if err != nil || created || p != nil {
		t.Fatalf("tombstoned fact must be skipped: p=%+v created=%v err=%v", p, created, err)
	}
	page, err := ListPendingProposals(acc, "", 20)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("skipped reflection candidates must not enter the queue: %+v err=%v", page, err)
	}
}

func TestReflectionProjectLessonAppendsOneLineAndSkipsDuplicates(t *testing.T) {
	setupMemoryConfig(t)
	acc := privateAccess()
	p, created, err := SubmitReflectionProjectLessonProposal(acc, "cook", "run build.py before editing JSON", "rule", "task-3")
	if err != nil || !created || p == nil {
		t.Fatalf("create lesson proposal: p=%+v created=%v err=%v", p, created, err)
	}
	if p.Source != ProposalSourceReflection || p.Payload.Content != "- run build.py before editing JSON\n" ||
		p.Payload.BaseExists || p.Payload.ContentSHA256 == "" || p.Provenance.SourceTaskID != "task-3" {
		t.Fatalf("unexpected lesson proposal: %+v", p)
	}
	second, created, err := SubmitReflectionProjectLessonProposal(acc, "cook", "- run build.py before editing JSON", "rule", "task-4")
	if err != nil || created || second == nil || second.ID != p.ID {
		t.Fatalf("duplicate pending rule must reuse the proposal: second=%+v created=%v err=%v", second, created, err)
	}
}

func TestProjectLessonCrashRecoveryAndSymlink(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	acc := privateAccess()
	acc.WriteAllowed = true

	p, err := SubmitProjectLessonProposal("cook", "规则A\n", "")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	p.State = ProposalApplying
	intent, _ := buildApplyIntent(p, acc, time.Now().UnixMilli())
	p.ApplyIntent = &intent
	if err := saveProposalLocked(p, cfg); err != nil {
		t.Fatalf("save applying: %v", err)
	}
	release, _ := lockMemory(cfg)
	release()
	recovered, err := loadProposalByID(p.ID, cfg)
	if err != nil || recovered.State != ProposalApplied {
		t.Fatalf("lesson recovery = %+v err=%v", recovered, err)
	}
	content, _, _ := readManagedLesson("cook", cfg)
	if content != "规则A\n" {
		t.Fatalf("recovered lesson = %q", content)
	}

	// crash after file write but before meta/state: same candidate hash is recognized.
	p2, err := SubmitProjectLessonProposal("cook", "规则B\n", "")
	if err != nil {
		t.Fatalf("submit p2: %v", err)
	}
	if err := os.WriteFile(lessonPath("cook", cfg), []byte(p2.Payload.Content), 0o600); err != nil {
		t.Fatalf("simulate file write: %v", err)
	}
	p2.State = ProposalApplying
	intent2, _ := buildApplyIntent(p2, acc, time.Now().UnixMilli())
	p2.ApplyIntent = &intent2
	if err := saveProposalLocked(p2, cfg); err != nil {
		t.Fatalf("save applying p2: %v", err)
	}
	release, _ = lockMemory(cfg)
	release()
	recovered2, _ := loadProposalByID(p2.ID, cfg)
	if recovered2.State != ProposalApplied {
		t.Fatalf("crash-after-write recovery = %+v", recovered2)
	}
	meta, _ := readLessonMeta("cook", cfg)
	if meta.ProposalID != p2.ID {
		t.Fatalf("meta not restored: %+v", meta)
	}

	// symlink target must be refused
	dir := projectsDir(cfg)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("outside\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(lessonPath("cook", cfg))
	if err := os.Symlink(outside, lessonPath("cook", cfg)); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := SubmitProjectLessonProposal("cook", "新规则\n", ""); err == nil {
		t.Fatal("symlinked lesson file must be refused at submit")
	}
}

func TestProposalPaginationDedupeAndCorrupt(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	acc := privateAccess()

	base := time.Now().Add(-10 * time.Minute).UnixMilli()
	var ids []string
	for i := 0; i < 5; i++ {
		p, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
			Operation{Action: "add", Content: "分页事实" + string(rune('A'+i))}, "")
		if err != nil {
			t.Fatalf("submit %d: %v", i, err)
		}
		p.CreatedAt = base + int64(i)*1000
		p.ExpiresAt = time.Now().Add(time.Hour).UnixMilli()
		if err := saveProposalLocked(p, cfg); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	page1, err := ListPendingProposals(acc, "", 2)
	if err != nil || len(page1.Items) != 2 || page1.NextCursor == "" {
		t.Fatalf("page1 = %+v err=%v", page1, err)
	}
	page2, err := ListPendingProposals(acc, page1.NextCursor, 2)
	if err != nil || len(page2.Items) != 2 || page2.NextCursor == "" {
		t.Fatalf("page2 = %+v err=%v", page2, err)
	}
	page3, err := ListPendingProposals(acc, page2.NextCursor, 2)
	if err != nil || len(page3.Items) != 1 || page3.NextCursor != "" {
		t.Fatalf("page3 = %+v err=%v", page3, err)
	}
	seen := map[string]bool{}
	for _, pg := range []ProposalPage{page1, page2, page3} {
		for _, it := range pg.Items {
			if seen[it.ID] {
				t.Fatalf("duplicate item across pages: %s", it.ID)
			}
			seen[it.ID] = true
		}
	}
	if len(seen) != 5 {
		t.Fatalf("paged %d items, want 5", len(seen))
	}

	// dedupe returns the same pending proposal
	dup, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "add", Content: "分页事实A"}, "")
	if err != nil {
		t.Fatalf("dedupe submit: %v", err)
	}
	if dup.ID != page1.Items[0].ID {
		t.Fatalf("dedupe returned %s, want %s", dup.ID, page1.Items[0].ID)
	}

	// corrupt file does not block other proposals and is shown in the list
	corruptPath := filepath.Join(proposalPendingDir(cfg), "prop_corrupt.json")
	if err := os.WriteFile(corruptPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	page, err := ListPendingProposals(acc, "", 100)
	if err != nil {
		t.Fatalf("list with corrupt file: %v", err)
	}
	corruptSeen := false
	for _, it := range page.Items {
		if it.Corrupt && it.ID == "prop_corrupt" {
			corruptSeen = true
		}
	}
	if !corruptSeen {
		t.Fatalf("corrupt proposal not surfaced: %+v", page.Items)
	}
	if _, err := ApproveProposal(acc, "prop_corrupt"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt proposal approve err = %v, want ErrCorrupt", err)
	}
	if _, err := os.Stat(corruptPath); err != nil {
		t.Fatal("corrupt proposal file must not be moved or deleted")
	}
	// groups must not see corrupt proposal IDs
	group := Access{Identity: identity.Identity{Channel: "telegram", ConversationID: "-9", PrincipalID: "7", IsGroup: true}}
	groupPage, err := ListPendingProposals(group, "", 100)
	if err != nil {
		t.Fatalf("group list: %v", err)
	}
	for _, it := range groupPage.Items {
		if it.Corrupt {
			t.Fatalf("group must not see corrupt proposal metadata: %+v", it)
		}
	}
}

func TestDeleteForgetPurgeProposals(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	acc := privateAccess()

	// delete removes pending proposals targeting the entry
	id := addEntry(t, acc, "将被删除")
	v := 1
	p, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "patch", ID: id, Version: &v, Content: "修改"}, "")
	if err != nil {
		t.Fatalf("submit patch: %v", err)
	}
	if _, err := DeleteByID(acc, id); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(proposalPendingDir(cfg), p.ID+".json")); !os.IsNotExist(err) {
		t.Fatalf("pending proposal not purged by delete: %v", err)
	}

	// forget removes ended audit records too
	added := addEntry(t, acc, "会被彻底遗忘")
	cfg.MemoryGlobalMaxChars = 200
	pAdd, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "add", Content: "遗忘事实"}, "")
	if err != nil {
		t.Fatalf("submit add: %v", err)
	}
	if _, err := ApproveProposal(acc, pAdd.ID); err != nil {
		t.Fatalf("approve add: %v", err)
	}
	_ = added
	list, _ := Query(acc, ToolArgs{Scope: "global", Operations: []Operation{{Action: "list"}}})
	var targetID string
	for _, e := range list.Entries {
		if e.Content == "遗忘事实" {
			targetID = e.ID
		}
	}
	if targetID == "" {
		t.Fatal("added fact missing")
	}
	if _, err := ForgetByID(acc, targetID); err != nil {
		t.Fatalf("forget: %v", err)
	}
	if _, err := os.Stat(filepath.Join(proposalEndedDir(cfg), pAdd.ID+".json")); !os.IsNotExist(err) {
		t.Fatalf("ended proposal not purged by forget: %v", err)
	}
}

func TestProposalCommands(t *testing.T) {
	setupMemoryConfig(t)
	acc := Access{Identity: identity.Identity{Channel: "telegram", ConversationID: "42", PrincipalID: "7"}}
	entry := addEntry(t, Access{Identity: acc.Identity, WriteAllowed: true}, "命令测试")
	v := 1
	p, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "patch", ID: entry, Version: &v, Content: "命令测试修改"}, "")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}

	r := ExecuteCommand(acc, "/memory pending")
	if !r.Success || !strings.Contains(r.Reply, p.ID) {
		t.Fatalf("pending command = %+v", r)
	}
	r = ExecuteCommand(acc, "/memory show "+p.ID)
	if !r.Success || !strings.Contains(r.Reply, "命令测试修改") {
		t.Fatalf("show command = %+v", r)
	}
	// a different private user gets the same "not found" for an invisible ID
	intruder := Access{Identity: identity.Identity{Channel: "telegram", ConversationID: "99", PrincipalID: "8"}}
	r = ExecuteCommand(intruder, "/memory show "+p.ID)
	if r.Success || !strings.Contains(r.Reply, "找不到该提案") {
		t.Fatalf("intruder show = %+v", r)
	}
	r = ExecuteCommand(acc, "/memory reject "+p.ID+" --reason 理由 含 空格")
	if !r.Success {
		t.Fatalf("reject command = %+v", r)
	}
	shown, _ := ShowProposal(acc, p.ID)
	if shown.Decision == nil || shown.Decision.Reason != "理由 含 空格" {
		t.Fatalf("reject reason = %+v", shown.Decision)
	}
	r = ExecuteCommand(acc, "/memory show "+p.ID)
	if !r.Success || !strings.Contains(r.Reply, "rejected") {
		t.Fatalf("rejected proposal should remain viewable: %+v", r)
	}
	r = ExecuteCommand(acc, "/memory approve "+p.ID)
	if r.Success || !strings.Contains(r.Reply, "找不到该提案") {
		t.Fatalf("approve rejected proposal = %+v", r)
	}
}

func TestProposalJSONRoundTrip(t *testing.T) {
	setupMemoryConfig(t)
	p, err := SubmitProjectLessonProposal("cook", "规则\n", "")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(proposalPendingDir(config.C()), p.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var decoded Proposal
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.ID != p.ID || decoded.Kind != ProposalKindProjectLesson || decoded.Payload.Content != "规则\n" {
		t.Fatalf("round trip = %+v", decoded)
	}
}

func TestProposalPendingLimitAndRetention(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	acc := privateAccess()
	cfg.MemoryProposalMaxPending = 2

	if _, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil, Operation{Action: "add", Content: "提议一"}, ""); err != nil {
		t.Fatalf("submit 1: %v", err)
	}
	if _, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil, Operation{Action: "add", Content: "提议二"}, ""); err != nil {
		t.Fatalf("submit 2: %v", err)
	}
	if _, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil, Operation{Action: "add", Content: "提议三"}, ""); err == nil {
		t.Fatal("submission past the pending limit must fail instead of evicting older proposals")
	}

	// ended proposals older than the retention window are removed; newer ones stay.
	old, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil, Operation{Action: "add", Content: "旧提案"}, "")
	if err == nil {
		t.Fatal("limit should still block new proposals")
	}
	cfg.MemoryProposalMaxPending = 10
	old, err = SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil, Operation{Action: "add", Content: "旧提案"}, "")
	if err != nil {
		t.Fatalf("submit old: %v", err)
	}
	old.State = ProposalRejected
	old.Decision = &ProposalDecision{Actor: "cli:local", At: time.Now().Add(-800 * time.Hour).UnixMilli(), Reason: "old"}
	if err := saveProposalLocked(old, cfg); err != nil {
		t.Fatalf("save old: %v", err)
	}
	recent, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil, Operation{Action: "add", Content: "新提案"}, "")
	if err != nil {
		t.Fatalf("submit recent: %v", err)
	}
	if _, err := ApproveProposal(acc, recent.ID); err != nil {
		t.Fatalf("approve recent: %v", err)
	}
	if _, err := CleanupProposals(cfg); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(proposalEndedDir(cfg), old.ID+".json")); !os.IsNotExist(err) {
		t.Fatalf("expired retention record not removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(proposalEndedDir(cfg), recent.ID+".json")); err != nil {
		t.Fatalf("recent ended record removed too early: %v", err)
	}
}

func TestRecoveryKeepsApplyingOnTransientError(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	acc := privateAccess()
	acc.WriteAllowed = true

	p, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "add", Content: "临时错误后恢复"}, "")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	p.State = ProposalApplying
	intent, _ := buildApplyIntent(p, acc, time.Now().UnixMilli())
	p.ApplyIntent = &intent
	if err := saveProposalLocked(p, cfg); err != nil {
		t.Fatalf("save applying: %v", err)
	}

	// Make the target unreadable (a directory at the store file path) to simulate a transient
	// I/O/read error during recovery.
	ns := Namespace{Scope: ScopeGlobal, Owner: "telegram:7"}
	path := namespaceFile(ns, cfg)
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	release, err := lockMemory(cfg)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	release()
	still, err := loadProposalByID(p.ID, cfg)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if still.State != ProposalApplying {
		t.Fatalf("transient error must keep the proposal applying, got %s", still.State)
	}

	// Remove the obstruction; the next lock acquisition completes the apply.
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	release, err = lockMemory(cfg)
	if err != nil {
		t.Fatalf("lock after restore: %v", err)
	}
	release()
	final, err := loadProposalByID(p.ID, cfg)
	if err != nil {
		t.Fatalf("reload final: %v", err)
	}
	if final.State != ProposalApplied {
		t.Fatalf("retry should apply the proposal, got %s", final.State)
	}
	list, _ := Query(acc, ToolArgs{Scope: "global", Operations: []Operation{{Action: "list"}}})
	if len(list.Entries) != 1 || list.Entries[0].Content != "临时错误后恢复" {
		t.Fatalf("entry missing after retry: %+v", list.Entries)
	}
}

func TestRecoveryMarksCorruptStoreStale(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	acc := privateAccess()
	acc.WriteAllowed = true

	p, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "add", Content: "损坏存储后的提案"}, "")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	p.State = ProposalApplying
	intent, _ := buildApplyIntent(p, acc, time.Now().UnixMilli())
	p.ApplyIntent = &intent
	if err := saveProposalLocked(p, cfg); err != nil {
		t.Fatalf("save applying: %v", err)
	}

	// A persistently corrupt namespace file must not pin the proposal in applying forever.
	ns := Namespace{Scope: ScopeGlobal, Owner: "telegram:7"}
	if err := os.MkdirAll(filepath.Dir(namespaceFile(ns, cfg)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(namespaceFile(ns, cfg), []byte("{not valid json"), 0o600); err != nil {
		t.Fatal(err)
	}

	release, err := lockMemory(cfg)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	release()
	final, err := loadProposalByID(p.ID, cfg)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if final.State != ProposalStale {
		t.Fatalf("corrupt store must resolve applying to stale, got %s", final.State)
	}
	if final.Decision == nil || !strings.Contains(final.Decision.Reason, "corrupt") {
		t.Fatalf("stale decision reason = %+v", final.Decision)
	}
	if n := countPendingFor(acc, cfg); n != 0 {
		t.Fatalf("stale proposal must not count toward the pending limit, got %d", n)
	}
	page, err := ListPendingProposals(acc, "", 20)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("stale proposal must leave the pending list: %+v err=%v", page, err)
	}
	if _, err := ApproveProposal(acc, p.ID); err == nil {
		t.Fatal("a stale proposal must not be approvable")
	}
}

func TestRecoveryMarksInvalidLessonContentStale(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	acc := privateAccess()
	acc.WriteAllowed = true

	p, err := SubmitProjectLessonProposal("cook", "规则\n", "")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	p.State = ProposalApplying
	intent, _ := buildApplyIntent(p, acc, time.Now().UnixMilli())
	p.ApplyIntent = &intent
	if err := saveProposalLocked(p, cfg); err != nil {
		t.Fatalf("save applying: %v", err)
	}
	if err := os.MkdirAll(projectsDir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lessonPath("cook", cfg), []byte{0xff, 0xfe, 0x00}, 0o600); err != nil {
		t.Fatal(err)
	}

	release, err := lockMemory(cfg)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	release()
	final, err := loadProposalByID(p.ID, cfg)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if final.State != ProposalStale {
		t.Fatalf("invalid lesson content must resolve applying to stale, got %s", final.State)
	}
}

func TestRecoveryMarksUnusableLessonTargetStale(t *testing.T) {
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "outside.md")
	if err := os.WriteFile(outsideFile, []byte("outside\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, cfg *config.Config)
	}{
		{
			name: "symlinked lesson file",
			setup: func(t *testing.T, cfg *config.Config) {
				if err := os.MkdirAll(projectsDir(cfg), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outsideFile, lessonPath("cook", cfg)); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "symlinked lesson directory",
			setup: func(t *testing.T, cfg *config.Config) {
				if err := os.MkdirAll(filepath.Dir(projectsDir(cfg)), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outsideDir, projectsDir(cfg)); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "oversized lesson file",
			setup: func(t *testing.T, cfg *config.Config) {
				if err := os.MkdirAll(projectsDir(cfg), 0o700); err != nil {
					t.Fatal(err)
				}
				big := strings.Repeat("a", maxLessonManagedBytes+1)
				if err := os.WriteFile(lessonPath("cook", cfg), []byte(big), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "lesson path is a directory",
			setup: func(t *testing.T, cfg *config.Config) {
				if err := os.MkdirAll(lessonPath("cook", cfg), 0o700); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupMemoryConfig(t)
			cfg := config.C()
			acc := privateAccess()
			acc.WriteAllowed = true

			p, err := SubmitProjectLessonProposal("cook", "规则\n", "")
			if err != nil {
				t.Fatalf("submit: %v", err)
			}
			tc.setup(t, cfg)
			p.State = ProposalApplying
			intent, _ := buildApplyIntent(p, acc, time.Now().UnixMilli())
			p.ApplyIntent = &intent
			if err := saveProposalLocked(p, cfg); err != nil {
				t.Fatalf("save applying: %v", err)
			}

			release, err := lockMemory(cfg)
			if err != nil {
				t.Fatalf("lock: %v", err)
			}
			release()
			final, err := loadProposalByID(p.ID, cfg)
			if err != nil {
				t.Fatalf("reload: %v", err)
			}
			if final.State != ProposalStale {
				t.Fatalf("%s must resolve applying to stale, got %s", tc.name, final.State)
			}
			if final.Decision == nil || final.Decision.Reason == "" {
				t.Fatalf("%s: stale decision missing reason: %+v", tc.name, final.Decision)
			}
		})
	}
}

func TestRecoveryLogsDeferredErrorMetadataOnly(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	acc := privateAccess()
	acc.WriteAllowed = true

	secret := "绝不应出现在恢复日志里的秘密"
	p, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "add", Content: secret}, "")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	p.State = ProposalApplying
	intent, _ := buildApplyIntent(p, acc, time.Now().UnixMilli())
	p.ApplyIntent = &intent
	if err := saveProposalLocked(p, cfg); err != nil {
		t.Fatalf("save applying: %v", err)
	}
	ns := Namespace{Scope: ScopeGlobal, Owner: "telegram:7"}
	path := namespaceFile(ns, cfg)
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}

	oldStderr := os.Stderr
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = pw
	release, lerr := lockMemory(cfg)
	if lerr == nil {
		release()
	}
	_ = pw.Close()
	os.Stderr = oldStderr
	out, _ := io.ReadAll(pr)
	_ = pr.Close()

	if lerr != nil {
		t.Fatalf("lock: %v", lerr)
	}
	logged := string(out)
	if !strings.Contains(logged, p.ID) || !strings.Contains(logged, "recovery deferred") {
		t.Fatalf("recovery failure must be logged with proposal ID: %q", logged)
	}
	if strings.Contains(logged, secret) {
		t.Fatalf("recovery log leaked proposal content: %q", logged)
	}
	_ = os.RemoveAll(path)
}

func TestForgetMatchPartialFailureOnlyPurgesRemovedProposals(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	cfg.MemoryPrincipalAliases = map[string]string{"telegram:7": "owner"}
	acc := privateAccess()

	globalID := addEntry(t, acc, "咖啡 global")
	pres, err := ApplyDirect(acc, ToolArgs{Scope: "personal", Project: strp(""), Operations: []Operation{{Action: "add", Content: "咖啡 personal"}}})
	if err != nil {
		t.Fatalf("personal add: %v", err)
	}
	personalID := pres.IDs[0]

	gv, pv := 1, 1
	pg, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopeGlobal, nil,
		Operation{Action: "patch", ID: globalID, Version: &gv, Content: "改global"}, "")
	if err != nil {
		t.Fatalf("submit global proposal: %v", err)
	}
	pp, err := SubmitMemoryChangeProposal(acc, ProposalSourceOperatorCommand, ScopePersonal, strp(""),
		Operation{Action: "patch", ID: personalID, Version: &pv, Content: "改personal"}, "")
	if err != nil {
		t.Fatalf("submit personal proposal: %v", err)
	}
	if _, err := RejectProposal(acc, pg.ID, ""); err != nil {
		t.Fatalf("reject global proposal: %v", err)
	}
	if _, err := RejectProposal(acc, pp.ID, ""); err != nil {
		t.Fatalf("reject personal proposal: %v", err)
	}

	orig := forgetMatchSaveDoc
	calls := 0
	forgetMatchSaveDoc = func(path string, d *doc) error {
		calls++
		if calls == 2 {
			return errors.New("simulated disk failure")
		}
		return orig(path, d)
	}
	t.Cleanup(func() { forgetMatchSaveDoc = orig })

	if _, err := ForgetMatch(acc, "咖啡"); err == nil {
		t.Fatal("expected partial failure")
	}

	nsGlobal, _ := Resolve(acc, ScopeGlobal, nil, cfg)
	gdoc, _ := readDoc(nsGlobal, cfg)
	globalRemoved := len(gdoc.Entries) == 0

	globalProposalPath := filepath.Join(proposalEndedDir(cfg), pg.ID+".json")
	personalProposalPath := filepath.Join(proposalEndedDir(cfg), pp.ID+".json")
	removedProposal, keptProposal := personalProposalPath, globalProposalPath
	if globalRemoved {
		removedProposal, keptProposal = globalProposalPath, personalProposalPath
	}
	if _, err := os.Stat(removedProposal); !os.IsNotExist(err) {
		t.Fatalf("ended proposal for the actually removed entry must be purged: %v", err)
	}
	if _, err := os.Stat(keptProposal); err != nil {
		t.Fatalf("proposal for the failed namespace must remain: %v", err)
	}
}

func TestProjectLessonRequiresExistingProject(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	acc := privateAccess()

	if _, err := SubmitProjectLessonProposal("ghost", "不存在的项目\n", ""); err == nil {
		t.Fatal("propose-lesson must reject a project that is not a DATA_ROOT first-level directory")
	}
	p, err := SubmitProjectLessonProposal("cook", "规则\n", "")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(cfg.DataRoot, "cook")); err != nil {
		t.Fatalf("remove project dir: %v", err)
	}
	res, err := ApproveProposal(acc, p.ID)
	if err != nil || !res.Stale {
		t.Fatalf("approval for a removed project must become stale: %+v err=%v", res, err)
	}
}
