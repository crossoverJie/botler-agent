package history

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxQueryRunes = 256

type queryPlan struct {
	required   []string
	bigrams    []string
	unigrams   []string
	ftsTerms   []string
	likeTerms  []string
	ftsMatch   string
	hasLiteral bool
}

func analyzeQuery(raw string) (queryPlan, error) {
	query := strings.TrimSpace(raw)
	if query == "" {
		return queryPlan{}, errors.New("history query is empty")
	}
	if utf8.RuneCountInString(query) > maxQueryRunes {
		return queryPlan{}, fmt.Errorf("history query exceeds %d characters; narrow the query", maxQueryRunes)
	}
	var plan queryPlan
	addHan := func(run []rune) {
		if len(run) == 0 {
			return
		}
		value := string(run)
		plan.required = appendUnique(plan.required, value)
		if len(run) == 1 {
			plan.unigrams = appendUnique(plan.unigrams, value)
			return
		}
		for i := 0; i+1 < len(run); i++ {
			plan.bigrams = appendUnique(plan.bigrams, string(run[i:i+2]))
		}
	}
	addToken := func(run []rune) {
		if len(run) == 0 || !containsWordRune(run) {
			return
		}
		value := string(run)
		plan.required = appendUnique(plan.required, value)
		if utf8.RuneCountInString(value) < 3 {
			plan.likeTerms = appendUnique(plan.likeTerms, value)
		} else {
			plan.ftsTerms = appendUnique(plan.ftsTerms, value)
		}
	}

	var han []rune
	var token []rune
	for _, r := range []rune(query) {
		switch {
		case unicode.In(r, unicode.Han):
			if len(token) > 0 {
				addToken(token)
				token = token[:0]
			}
			han = append(han, r)
		case unicode.IsSpace(r):
			addHan(han)
			han = han[:0]
			addToken(token)
			token = token[:0]
		default:
			if len(han) > 0 {
				addHan(han)
				han = han[:0]
			}
			token = append(token, r)
		}
	}
	addHan(han)
	addToken(token)
	if len(plan.required) == 0 {
		return queryPlan{}, errors.New("history query has no searchable text")
	}
	plan.hasLiteral = true
	plan.ftsMatch = ftsExpression(plan.ftsTerms)
	return plan, nil
}

func containsWordRune(runes []rune) bool {
	for _, r := range runes {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return true
		}
	}
	return false
}

func appendUnique(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func ftsExpression(terms []string) string {
	if len(terms) == 0 {
		return ""
	}
	quoted := make([]string, 0, len(terms))
	for _, term := range terms {
		quoted = append(quoted, `"`+strings.ReplaceAll(term, `"`, `""`)+`"`)
	}
	return strings.Join(quoted, " AND ")
}

func literalMatches(text string, required []string) bool {
	lowerText := strings.ToLower(text)
	for _, value := range required {
		if isHanString(value) {
			if !strings.Contains(text, value) {
				return false
			}
			continue
		}
		if !strings.Contains(lowerText, strings.ToLower(value)) {
			return false
		}
	}
	return true
}

func isHanString(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if !unicode.In(r, unicode.Han) {
			return false
		}
	}
	return true
}

func escapeLike(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `%`, `\%`)
	value = strings.ReplaceAll(value, `_`, `\_`)
	return "%" + value + "%"
}

func truncateRunes(value string, limit int) (string, bool) {
	if limit <= 0 {
		return "", value != ""
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value, false
	}
	return string(runes[:limit]), true
}

func queryTokens(raw string) []string {
	query := strings.TrimSpace(raw)
	if query == "" {
		return nil
	}
	var out []string
	var han []rune
	var token []rune
	addHan := func(run []rune) {
		if len(run) < 2 {
			return
		}
		if len(run) <= 4 {
			out = appendUnique(out, string(run))
			return
		}
		before := len(out)
		for start := len(run) - 4; start >= 0; start -= 3 {
			out = appendUnique(out, string(run[start:start+4]))
			if len(out)-before >= 5 {
				break
			}
		}
		if len(out) == before {
			out = appendUnique(out, string(run[:4]))
		}
	}
	addToken := func(run []rune) {
		if len(run) >= 3 && containsWordRune(run) {
			out = appendUnique(out, string(run))
		}
	}
	for _, r := range []rune(query) {
		switch {
		case unicode.In(r, unicode.Han):
			if len(token) > 0 {
				addToken(token)
				token = token[:0]
			}
			han = append(han, r)
		case unicode.IsSpace(r) || unicode.IsPunct(r):
			addHan(han)
			han = han[:0]
			addToken(token)
			token = token[:0]
		default:
			if len(han) > 0 {
				addHan(han)
				han = han[:0]
			}
			token = append(token, r)
		}
	}
	addHan(han)
	addToken(token)
	if len(out) > 5 {
		out = out[:5]
	}
	return out
}
