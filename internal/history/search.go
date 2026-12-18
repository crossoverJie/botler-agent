package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/deletion"
)

type pendingExclusion struct {
	intent deletion.Intent
	ids    map[string]bool
}

// Query executes one read-only history action. Scope comes only from Access.
func Query(ctx context.Context, acc Access, cfg *config.Config, args Args) (SearchResult, error) {
	if cfg == nil {
		cfg = config.C()
	}
	filter, err := accessScopeFilter(acc, cfg)
	if err != nil {
		return SearchResult{}, err
	}
	if err := validateProjectArg(acc, args.Project); err != nil {
		return SearchResult{}, err
	}
	db, err := Open(cfg)
	if err != nil {
		return SearchResult{}, err
	}
	defer db.Close()
	var result SearchResult
	switch strings.ToLower(strings.TrimSpace(args.Action)) {
	case ActionContext:
		result, err = db.context(ctx, acc, filter, args)
	case ActionRange:
		result, err = db.search(ctx, acc, filter, args, true)
	case "", ActionSearch:
		result, err = db.search(ctx, acc, filter, args, false)
	default:
		return SearchResult{}, fmt.Errorf("unknown history action %q", args.Action)
	}
	if err != nil {
		return SearchResult{}, err
	}
	result.IndexDegraded = db.indexDegraded(ctx, acc)
	result.IndexLag = db.indexLag(ctx, acc)
	return result, nil
}

func validateProjectArg(acc Access, project string) error {
	project = strings.TrimSpace(project)
	if project == "" {
		return nil
	}
	for _, selected := range acc.SelectedProjects {
		if selected == project {
			return nil
		}
	}
	return fmt.Errorf("project %q is not among the projects allowed for this task", project)
}

func (d *DB) search(ctx context.Context, acc Access, filter scopeFilter, args Args, rangeOnly bool) (SearchResult, error) {
	plan := queryPlan{hasLiteral: false}
	var err error
	if !rangeOnly {
		plan, err = analyzeQuery(args.Query)
		if err != nil {
			return SearchResult{}, err
		}
	}
	if args.From != nil && args.To != nil && *args.From > *args.To {
		return SearchResult{}, errors.New("history time range is inverted")
	}
	limit := args.Limit
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	maxLimit := maxSearchLimit
	if rangeOnly {
		maxLimit = maxRangeLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	exclusions, err := loadExclusions(d.cfg)
	if err != nil {
		return SearchResult{}, fmt.Errorf("%w: cannot verify pending history deletions: %v", ErrUnavailable, err)
	}
	queryHash, scopeHash := cursorBinding(actionName(rangeOnly), args.Query, filter, args)
	expected := cursorPayload{
		Action: actionName(rangeOnly), QueryHash: queryHash, ScopeHash: scopeHash,
		Project: strings.TrimSpace(args.Project), From: args.From, To: args.To,
	}
	afterTime, afterID := int64(0), ""
	if strings.TrimSpace(args.Cursor) != "" {
		payload, err := decodeCursor(d.key, args.Cursor, expected)
		if err != nil {
			return SearchResult{}, err
		}
		afterTime, afterID = payload.LastTime, payload.LastID
	}
	indexWhere := make([]string, 0, len(plan.bigrams)+len(plan.unigrams)+1)
	indexParams := make([]any, 0, len(plan.bigrams)+len(plan.unigrams)+1)
	literalWhere := make([]string, 0, len(plan.likeTerms)+len(plan.required))
	literalParams := make([]any, 0, len(plan.likeTerms)+len(plan.required))
	if !rangeOnly {
		for _, term := range plan.bigrams {
			indexWhere = append(indexWhere, `EXISTS (SELECT 1 FROM history_bigrams b WHERE b.record_id=r.id AND b.term=?)`)
			indexParams = append(indexParams, term)
		}
		for _, term := range plan.unigrams {
			indexWhere = append(indexWhere, `EXISTS (SELECT 1 FROM history_unigrams u WHERE u.record_id=r.id AND u.term=?)`)
			indexParams = append(indexParams, term)
		}
		if plan.ftsMatch != "" {
			indexWhere = append(indexWhere, `r.id IN (SELECT record_id FROM history_fts WHERE history_fts MATCH ?)`)
			indexParams = append(indexParams, plan.ftsMatch)
		}
		for _, term := range plan.likeTerms {
			literalWhere = append(literalWhere, `LOWER(r.text) LIKE ? ESCAPE '\'`)
			literalParams = append(literalParams, escapeLike(strings.ToLower(term)))
		}
		for _, term := range plan.required {
			if isHanString(term) {
				literalWhere = append(literalWhere, `INSTR(r.text, ?) > 0`)
				literalParams = append(literalParams, term)
			} else {
				literalWhere = append(literalWhere, `INSTR(LOWER(r.text), LOWER(?)) > 0`)
				literalParams = append(literalParams, term)
			}
		}
	}
	bounded := len(plan.likeTerms) > 0
	boundedLimit := d.cfg.HistoryBoundedLikeLimit
	if boundedLimit <= 0 || boundedLimit > 10_000 {
		boundedLimit = 10_000
	}
	const recordColumns = `r.id, r.source_type, r.source_ref, r.batch_id, r.scope_id, r.project,
		r.created_at, r.epoch, r.seq, r.text, r.original_chars,
		r.imported_anonymous`
	afterExclusions, err := loadExclusions(d.cfg)
	if err != nil {
		return SearchResult{}, fmt.Errorf("%w: cannot verify pending history deletions: %v", ErrUnavailable, err)
	}
	out := SearchResult{Action: actionName(rangeOnly), Results: []Result{}, Bounded: bounded}
	fetch := func(scanAfterTime int64, scanAfterID string, pageLimit int) ([]Record, error) {
		where, params := d.baseFilters(acc, filter, args, scanAfterTime, scanAfterID)
		where = append(where, indexWhere...)
		params = append(params, indexParams...)
		if bounded {
			where, params = appendExclusionSQL(where, params, exclusions)
			inner := `SELECT ` + recordColumns + ` FROM history_records r`
			if len(where) > 0 {
				inner += " WHERE " + strings.Join(where, " AND ")
			}
			inner += " ORDER BY r.created_at DESC, r.id DESC LIMIT ?"
			params = append(params, pageLimit)
			query := `WITH candidates AS MATERIALIZED (` + inner + `)
				SELECT r.id, r.source_type, r.source_ref, r.batch_id, r.scope_id, r.project,
				r.created_at, r.epoch, r.seq, r.text, r.original_chars,
				r.imported_anonymous FROM candidates r
				ORDER BY r.created_at DESC, r.id DESC`
			return d.scanRecords(ctx, query, params...)
		}
		where = append(where, literalWhere...)
		params = append(params, literalParams...)
		where, params = appendExclusionSQL(where, params, exclusions)
		query := `SELECT ` + recordColumns + ` FROM history_records r`
		if len(where) > 0 {
			query += " WHERE " + strings.Join(where, " AND ")
		}
		query += " ORDER BY r.created_at DESC, r.id DESC LIMIT ?"
		params = append(params, pageLimit)
		return d.scanRecords(ctx, query, params...)
	}

	pageSize := limit*4 + 10
	if pageSize < 50 {
		pageSize = 50
	}
	if bounded {
		pageSize = boundedLimit
	}
	remainingCap := boundedLimit
	scanAfterTime, scanAfterID := afterTime, afterID
	var verified []Record
	capExhausted := false
	for {
		pageLimit := pageSize
		if bounded {
			if remainingCap <= 0 {
				capExhausted = true
				break
			}
			if pageLimit > remainingCap {
				pageLimit = remainingCap
			}
			remainingCap -= pageLimit
		}
		candidates, err := fetch(scanAfterTime, scanAfterID, pageLimit)
		if err != nil {
			return SearchResult{}, err
		}
		if len(candidates) == 0 {
			break
		}
		for _, record := range candidates {
			scanAfterTime, scanAfterID = record.CreatedAt, record.ID
			if excludedBy(record, exclusions) || excludedBy(record, afterExclusions) {
				continue
			}
			if plan.hasLiteral && !literalMatches(record.Text, plan.required) {
				continue
			}
			verified = append(verified, record)
			if len(verified) > limit {
				break
			}
		}
		if len(verified) > limit {
			if bounded && remainingCap == 0 {
				capExhausted = true
			}
			break
		}
		if len(candidates) < pageLimit {
			break
		}
		if bounded && remainingCap == 0 {
			capExhausted = true
			break
		}
	}
	out.Truncated = capExhausted

	resultCount := len(verified)
	if resultCount > limit {
		resultCount = limit
	}
	for _, record := range verified[:resultCount] {
		text, truncated := truncateRunes(record.Text, maxSnippetChars)
		out.Results = append(out.Results, Result{
			ID: record.ID, Time: record.CreatedAt, Project: record.Project,
			SourceType: record.SourceType, Text: text,
			OriginalLen: record.OriginalChars, Truncated: truncated,
		})
	}
	if len(verified) > limit && resultCount > 0 {
		last := verified[resultCount-1]
		expected.LastTime, expected.LastID = last.CreatedAt, last.ID
		token, err := encodeCursor(d.key, expected)
		if err != nil {
			return SearchResult{}, err
		}
		out.NextCursor = token
	}
	return out, nil
}

func actionName(rangeOnly bool) string {
	if rangeOnly {
		return ActionRange
	}
	return ActionSearch
}

func (d *DB) baseFilters(acc Access, filter scopeFilter, args Args, afterTime int64, afterID string) ([]string, []any) {
	var where []string
	var params []any
	where = append(where, `NOT EXISTS (
		SELECT 1 FROM history_batches b
		WHERE b.batch_id=r.batch_id AND b.source_missing=1
	)`)
	scopeParts := make([]string, 0, 3)
	if len(filter.unrestricted) > 0 {
		placeholders, values := placeholders(filter.unrestricted)
		scopeParts = append(scopeParts, "r.scope_id IN ("+placeholders+")")
		params = append(params, values...)
	}
	if filter.anonymous {
		scopeParts = append(scopeParts, "r.imported_anonymous=1")
	}
	if len(scopeParts) == 0 {
		where = append(where, "0")
	} else {
		where = append(where, "("+strings.Join(scopeParts, " OR ")+")")
	}
	project := strings.TrimSpace(args.Project)
	if project != "" {
		where = append(where, "r.project=?")
		params = append(params, project)
	} else if projects := uniqueProjects(acc.SelectedProjects); len(projects) > 0 {
		placeholders, values := placeholders(projects)
		where = append(where, "r.project IN ("+placeholders+")")
		params = append(params, values...)
	}
	if args.From != nil {
		where = append(where, "r.created_at>=?")
		params = append(params, *args.From)
	}
	if args.To != nil {
		where = append(where, "r.created_at<=?")
		params = append(params, *args.To)
	}
	if afterID != "" {
		where = append(where, "(r.created_at<? OR (r.created_at=? AND r.id<?))")
		params = append(params, afterTime, afterTime, afterID)
	}
	return where, params
}

func placeholders(values []string) (string, []any) {
	marks := make([]string, len(values))
	args := make([]any, len(values))
	for i, value := range values {
		marks[i] = "?"
		args[i] = value
	}
	return strings.Join(marks, ","), args
}

func loadExclusions(cfg *config.Config) ([]pendingExclusion, error) {
	stored, err := deletion.List(cfg)
	if err != nil {
		return nil, err
	}
	out := make([]pendingExclusion, 0, len(stored))
	for _, entry := range stored {
		item := pendingExclusion{intent: entry.Intent, ids: map[string]bool{}}
		for _, id := range entry.Intent.RecordIDs {
			item.ids[id] = true
		}
		out = append(out, item)
	}
	return out, nil
}

func excludedBy(record Record, exclusions []pendingExclusion) bool {
	for _, exclusion := range exclusions {
		if exclusion.ids[record.ID] {
			return true
		}
		intent := exclusion.intent
		if intent.SourceType != "" && intent.SourceType != record.SourceType {
			continue
		}
		if intent.SessionRef != "" && intent.SessionRef != record.SourceRef && intent.BatchID != record.BatchID {
			continue
		}
		if intent.BatchID != "" && intent.BatchID == record.BatchID {
			return true
		}
		for _, value := range intent.SeqRanges {
			if value.Epoch == record.Epoch && record.Seq >= value.First && record.Seq <= value.Last {
				return true
			}
		}
	}
	return false
}

func appendExclusionSQL(where []string, params []any, exclusions []pendingExclusion) ([]string, []any) {
	for _, exclusion := range exclusions {
		intent := exclusion.intent
		ids := append([]string(nil), intent.RecordIDs...)
		sort.Strings(ids)
		ids = compactStrings(ids)
		var parts []string
		if len(ids) > 0 {
			marks, values := placeholders(ids)
			parts = append(parts, "r.id IN ("+marks+")")
			params = append(params, values...)
		}
		var rangeParts []string
		var rangeParams []any
		for _, value := range intent.SeqRanges {
			rangeParts = append(rangeParts, "(r.epoch=? AND r.seq>=? AND r.seq<=?)")
			rangeParams = append(rangeParams, value.Epoch, value.First, value.Last)
		}
		if len(rangeParts) > 0 && intent.SourceType != "" && intent.SessionRef != "" {
			parts = append(parts, "(r.source_type=? AND r.source_ref=? AND ("+strings.Join(rangeParts, " OR ")+"))")
			params = append(params, intent.SourceType, intent.SessionRef)
			params = append(params, rangeParams...)
		}
		if len(parts) > 0 {
			where = append(where, "NOT ("+strings.Join(parts, " OR ")+")")
		}
	}
	return where, params
}

func compactStrings(values []string) []string {
	out := values[:0]
	for _, value := range values {
		if len(out) == 0 || out[len(out)-1] != value {
			out = append(out, value)
		}
	}
	return out
}

func (d *DB) context(ctx context.Context, acc Access, filter scopeFilter, args Args) (SearchResult, error) {
	if strings.TrimSpace(args.RecordID) == "" {
		return SearchResult{}, errors.New("history context requires a record id")
	}
	exclusions, err := loadExclusions(d.cfg)
	if err != nil {
		return SearchResult{}, err
	}
	where, params := d.baseFilters(acc, filter, Args{}, 0, "")
	where = append(where, "r.id=?")
	params = append(params, strings.TrimSpace(args.RecordID))
	where, params = appendExclusionSQL(where, params, exclusions)
	query := `SELECT r.id, r.source_type, r.source_ref, r.batch_id, r.scope_id, r.project,
		r.created_at, r.epoch, r.seq, r.text, r.original_chars,
		r.imported_anonymous FROM history_records r WHERE ` + strings.Join(where, " AND ")
	var target Record
	err = d.sql.QueryRowContext(ctx, query, params...).Scan(
		&target.ID, &target.SourceType, &target.SourceRef, &target.BatchID, &target.ScopeID,
		&target.Project, &target.CreatedAt, &target.Epoch, &target.Seq, &target.Text,
		&target.OriginalChars, &target.ImportedAnonymous,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return SearchResult{}, errors.New("history record is not available in this scope")
	}
	if err != nil {
		return SearchResult{}, sqliteError(err)
	}
	if excludedBy(target, exclusions) {
		return SearchResult{}, errors.New("history record is pending deletion")
	}
	before := args.Before
	after := args.After
	if before <= 0 {
		before = 1
	}
	if after <= 0 {
		after = 1
	}
	before = min(before, maxContextWindow)
	after = min(after, maxContextWindow)
	ordered, err := d.neighbors(ctx, target, before, after, filter, acc, exclusions)
	if err != nil {
		return SearchResult{}, err
	}
	out := SearchResult{Action: ActionContext, Results: make([]Result, 0, len(ordered))}
	for _, record := range ordered {
		text, truncated := truncateRunes(record.Text, maxContextChars)
		out.Results = append(out.Results, Result{
			ID: record.ID, Time: record.CreatedAt, Project: record.Project,
			SourceType: record.SourceType, Text: text,
			OriginalLen: record.OriginalChars, Truncated: truncated,
		})
	}
	return out, nil
}

func (d *DB) neighbors(ctx context.Context, target Record, before, after int, filter scopeFilter, acc Access, exclusions []pendingExclusion) ([]Record, error) {
	where, params := d.baseFilters(acc, filter, Args{}, 0, "")
	where = append(where,
		"r.source_type=?", "r.source_ref=?",
		"(r.created_at<? OR (r.created_at=? AND r.id<?))",
	)
	params = append(params, target.SourceType, target.SourceRef, target.CreatedAt, target.CreatedAt, target.ID)
	where, params = appendExclusionSQL(where, params, exclusions)
	query := `SELECT r.id, r.source_type, r.source_ref, r.batch_id, r.scope_id, r.project,
		r.created_at, r.epoch, r.seq, r.text, r.original_chars,
		r.imported_anonymous FROM history_records r WHERE ` + strings.Join(where, " AND ") +
		` ORDER BY r.created_at DESC, r.id DESC LIMIT ?`
	params = append(params, before)
	beforeRows, err := d.scanRecords(ctx, query, params...)
	if err != nil {
		return nil, err
	}

	where, params = d.baseFilters(acc, filter, Args{}, 0, "")
	where = append(where,
		"r.source_type=?", "r.source_ref=?",
		"(r.created_at>? OR (r.created_at=? AND r.id>?))",
	)
	params = append(params, target.SourceType, target.SourceRef, target.CreatedAt, target.CreatedAt, target.ID)
	where, params = appendExclusionSQL(where, params, exclusions)
	query = `SELECT r.id, r.source_type, r.source_ref, r.batch_id, r.scope_id, r.project,
		r.created_at, r.epoch, r.seq, r.text, r.original_chars,
		r.imported_anonymous FROM history_records r WHERE ` + strings.Join(where, " AND ") +
		` ORDER BY r.created_at ASC, r.id ASC LIMIT ?`
	params = append(params, after)
	afterRows, err := d.scanRecords(ctx, query, params...)
	if err != nil {
		return nil, err
	}
	sort.Slice(beforeRows, func(i, j int) bool { return beforeRows[i].CreatedAt < beforeRows[j].CreatedAt })
	out := append([]Record{}, beforeRows...)
	out = append(out, target)
	out = append(out, afterRows...)
	return out, nil
}

func (d *DB) scanRecords(ctx context.Context, query string, params ...any) ([]Record, error) {
	rows, err := d.sql.QueryContext(ctx, query, params...)
	if err != nil {
		return nil, sqliteError(err)
	}
	defer rows.Close()
	var out []Record
	for rows.Next() {
		var record Record
		if err := rows.Scan(
			&record.ID, &record.SourceType, &record.SourceRef, &record.BatchID, &record.ScopeID,
			&record.Project, &record.CreatedAt, &record.Epoch, &record.Seq, &record.Text,
			&record.OriginalChars, &record.ImportedAnonymous,
		); err != nil {
			return nil, sqliteError(err)
		}
		out = append(out, record)
	}
	return out, rows.Err()
}

func (d *DB) indexLag(ctx context.Context, acc Access) int64 {
	var updated int64
	if acc.AnonymousImport {
		_ = d.sql.QueryRowContext(ctx, `SELECT COALESCE(MAX(created_at), 0) FROM history_batches`).Scan(&updated)
	} else if sessionKey := acc.Identity.SessionKey(); sessionKey != "" {
		_ = d.sql.QueryRowContext(ctx, `SELECT COALESCE(updated_at, 0) FROM history_sources
			WHERE source_type=? AND source_ref=?`,
			SourceConversationArchive, SessionRef(sessionKey)).Scan(&updated)
	}
	if updated == 0 {
		return 0
	}
	lag := time.Now().UnixMilli() - updated
	if lag < 0 {
		return 0
	}
	return lag
}

func (d *DB) indexDegraded(ctx context.Context, acc Access) bool {
	if acc.AnonymousImport {
		return importManifestHasErrors(d.cfg)
	}
	sessionKey := acc.Identity.SessionKey()
	if sessionKey == "" {
		return false
	}
	var one int
	if err := d.sql.QueryRowContext(ctx, `SELECT 1 FROM history_sources
		WHERE source_type=? AND source_ref=? AND last_error<>'' LIMIT 1`,
		SourceConversationArchive, SessionRef(sessionKey)).Scan(&one); err == nil {
		return true
	}
	return false
}
