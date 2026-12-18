package history

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand"
	"os"
	"sort"
	"strconv"
	"testing"
	"time"
)

type gateQuery struct {
	name string
	text string
}

// TestSearchGateCorpus is opt-in because the documented gate requires 100k and 1M row runs.
// Example: HISTORY_GATE_CORPUS_ROWS=1000000 go test ./internal/history -run TestSearchGateCorpus -count=1 -v
func TestSearchGateCorpus(t *testing.T) {
	rawRows := os.Getenv("HISTORY_GATE_CORPUS_ROWS")
	if rawRows == "" {
		t.Skip("set HISTORY_GATE_CORPUS_ROWS to run the corpus gate")
	}
	rows, err := strconv.Atoi(rawRows)
	if err != nil || rows < 100_000 {
		t.Fatalf("invalid HISTORY_GATE_CORPUS_ROWS=%q", rawRows)
	}
	cfg := historyTestConfig(t)
	db, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	key, _ := ensureKey(cfg)
	scope := ConversationScope(key, SessionRef("telegram:dm:42"), false, "notes")
	seed := time.Now().Add(-24 * time.Hour).UnixMilli()
	if err := seedGateCorpus(db, scope, rows, seed); err != nil {
		t.Fatal(err)
	}
	queries := []gateQuery{
		{name: "single-han", text: "查"},
		{name: "two-han", text: "咖啡"},
		{name: "two-han-2", text: "香蕉"},
		{name: "four-han", text: "项目进度"},
		{name: "trigram-latin", text: "docker volume"},
		{name: "trigram-symbol", text: "C++"},
		{name: "short-like", text: "C+"},
	}
	acc := privateAccess()
	for _, query := range queries {
		durations := make([]time.Duration, 0, 50)
		for i := 0; i < 50; i++ {
			started := time.Now()
			got, err := Query(context.Background(), acc, cfg, Args{Action: ActionSearch, Query: query.text})
			durations = append(durations, time.Since(started))
			if err != nil {
				t.Fatalf("%s: %v", query.name, err)
			}
			seen := map[string]bool{}
			for _, result := range got.Results {
				seen[result.ID] = true
			}
			for seedIndex := 0; seedIndex < 3; seedIndex++ {
				id := fmt.Sprintf("gate_%s_%d", query.name, seedIndex)
				if !seen[id] {
					t.Fatalf("%s missed seed %s; results=%v", query.name, id, seen)
				}
			}
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p95 := durations[int(float64(len(durations)-1)*0.95)]
		t.Logf("query=%s rows=%d p50=%s p95=%s", query.name, rows, durations[len(durations)/2], p95)
		limit := 250 * time.Millisecond
		if query.name == "single-han" || query.name == "short-like" {
			limit = 500 * time.Millisecond
		}
		if p95 > limit {
			t.Fatalf("%s p95 %s exceeds %s", query.name, p95, limit)
		}
	}
	var records, bigrams, unigrams int
	_ = db.sql.QueryRow(`SELECT COUNT(*) FROM history_records`).Scan(&records)
	_ = db.sql.QueryRow(`SELECT COUNT(*) FROM history_bigrams`).Scan(&bigrams)
	_ = db.sql.QueryRow(`SELECT COUNT(*) FROM history_unigrams`).Scan(&unigrams)
	st, _ := os.Stat(DBPath(cfg))
	t.Logf("records=%d bigrams=%d unigrams=%d db_bytes=%d", records, bigrams, unigrams, st.Size())
}

func seedGateCorpus(db *DB, scope string, rows int, started int64) error {
	tx, err := db.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	insertRecord, err := tx.Prepare(`INSERT INTO history_records
		(id, source_type, source_record_id, source_ref, batch_id, scope_id, project, content_hash,
		 created_at, epoch, seq, text, original_chars, imported_anonymous, indexed_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,0,?)`)
	if err != nil {
		return err
	}
	defer insertRecord.Close()
	insertBigram, err := tx.Prepare(`INSERT OR IGNORE INTO history_bigrams(term, record_id) VALUES(?,?)`)
	if err != nil {
		return err
	}
	defer insertBigram.Close()
	insertUnigram, err := tx.Prepare(`INSERT OR IGNORE INTO history_unigrams(term, record_id) VALUES(?,?)`)
	if err != nil {
		return err
	}
	defer insertUnigram.Close()
	insertFTS, err := tx.Prepare(`INSERT INTO history_fts(record_id, body) VALUES(?,?)`)
	if err != nil {
		return err
	}
	defer insertFTS.Close()
	rng := rand.New(rand.NewSource(42))
	fillers := []string{"会议", "计划", "旅行", "健康", "阅读", "代码", "文档", "练习", "总结", "安排", "提醒", "预算", "清单", "笔记", "家庭", "工作", "專案進度", "咖啡咖啡"}
	occasional := []string{" 咖啡 ", " 香蕉 ", " 项目进度 ", " docker volume ", " Docker Volume ", " C++ ", " 查 ", " /path/src/file.go "}
	put := func(id, text string, seq int) error {
		sum := sha256.Sum256([]byte(text))
		if _, err := insertRecord.Exec(
			id, SourceConversationArchive, id, "gate-source", "", scope, "notes",
			hex.EncodeToString(sum[:]), started+int64(seq), 1, seq, text,
			len([]rune(text)), started,
		); err != nil {
			return err
		}
		bigrams, unigrams := hanTerms(text)
		for _, term := range bigrams {
			if _, err := insertBigram.Exec(term, id); err != nil {
				return err
			}
		}
		for _, term := range unigrams {
			if _, err := insertUnigram.Exec(term, id); err != nil {
				return err
			}
		}
		_, err := insertFTS.Exec(id, text)
		return err
	}
	for i := 0; i < rows; i++ {
		text := "第" + strconv.Itoa(i%97) + "条 " + fillers[rng.Intn(len(fillers))] + fillers[rng.Intn(len(fillers))]
		if rng.Intn(200) == 0 {
			text += occasional[rng.Intn(len(occasional))]
		}
		if rng.Intn(100) == 0 {
			text += " /path/src/file.go"
		}
		id := "gate_row_" + strconv.Itoa(i)
		if err := put(id, text, i); err != nil {
			return err
		}
	}
	queries := []gateQuery{
		{name: "single-han", text: "查"},
		{name: "two-han", text: "咖啡"},
		{name: "two-han-2", text: "香蕉"},
		{name: "four-han", text: "项目进度"},
		{name: "trigram-latin", text: "docker volume"},
		{name: "trigram-symbol", text: "C++"},
		{name: "short-like", text: "C+"},
	}
	for qIndex, query := range queries {
		for seedIndex := 0; seedIndex < 3; seedIndex++ {
			id := fmt.Sprintf("gate_%s_%d", query.name, seedIndex)
			text := "种子 " + query.text + " 独立记录"
			if err := put(id, text, rows+qIndex*3+seedIndex); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
