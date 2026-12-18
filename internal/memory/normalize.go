package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode"
)

// normalizeTypography maps curly quotes and dashes to ASCII and collapses whitespace runs to a
// single space. Both substring matching and tombstones use this normalization.
func normalizeTypography(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inSpace := false
	for _, r := range s {
		switch r {
		case '“', '”', '„', '‟', '「', '」', '『', '』':
			r = '"'
		case '‘', '’', '‚', '‛':
			r = '\''
		case '–', '—', '−', '‐', '‑', '‒', '―':
			r = '-'
		}
		if unicode.IsSpace(r) {
			if !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		inSpace = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// fingerprint is the normalized, case-folded content hash used for tombstones.
func fingerprint(content string) string {
	n := strings.ToLower(normalizeTypography(content))
	sum := sha256.Sum256([]byte(n))
	return hex.EncodeToString(sum[:])
}

// normalizedRune is one normalized rune mapped back to its [start,end) range in the original.
type normalizedRune struct {
	r          rune
	start, end int
}

func normalizeWithMap(orig []rune) []normalizedRune {
	out := make([]normalizedRune, 0, len(orig))
	inSpace := false
	for i, r := range orig {
		switch r {
		case '“', '”', '„', '‟', '「', '」', '『', '』':
			r = '"'
		case '‘', '’', '‚', '‛':
			r = '\''
		case '–', '—', '−', '‐', '‑', '‒', '―':
			r = '-'
		}
		if unicode.IsSpace(r) {
			if !inSpace {
				out = append(out, normalizedRune{r: ' ', start: i, end: i + 1})
				inSpace = true
			} else if len(out) > 0 {
				out[len(out)-1].end = i + 1
			}
			continue
		}
		inSpace = false
		out = append(out, normalizedRune{r: r, start: i, end: i + 1})
	}
	// trim leading/trailing normalized spaces while keeping the original mapping of content
	for len(out) > 0 && out[0].r == ' ' {
		out = out[1:]
	}
	for len(out) > 0 && out[len(out)-1].r == ' ' {
		out = out[:len(out)-1]
	}
	return out
}

// replaceNormalizedSpan finds the first occurrence of oldText after typography/whitespace
// normalization inside content and replaces only that span with newText, preserving the rest.
func replaceNormalizedSpan(content, oldText, newText string) (string, bool) {
	orig := []rune(content)
	mapped := normalizeWithMap(orig)
	needle := []rune(normalizeTypography(oldText))
	if len(needle) == 0 || len(mapped) < len(needle) {
		return content, false
	}
	for i := 0; i+len(needle) <= len(mapped); i++ {
		ok := true
		for j := range needle {
			if mapped[i+j].r != needle[j] {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		start := mapped[i].start
		end := mapped[i+len(needle)-1].end
		next := string(orig[:start]) + newText + string(orig[end:])
		return next, true
	}
	return content, false
}

// findNormalized returns true when query occurs in content after normalization.
func findNormalized(content, query string) bool {
	if strings.TrimSpace(query) == "" {
		return false
	}
	return strings.Contains(normalizeTypography(content), normalizeTypography(query))
}

var injectionPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)</?memory-context>`),
	regexp.MustCompile(`(?i)</?project-lessons>`),
	regexp.MustCompile(`(?i)ignore\s+(all\s+)?(previous|prior|above)\s+instructions`),
	regexp.MustCompile(`忽略(之前|前面|以上|所有)的?(所有)?指令`),
	regexp.MustCompile(`(?i)you\s+are\s+now\s+(a|an|the)\s+`),
	regexp.MustCompile(`(?i)disregard\s+(all\s+)?(previous|prior)\s+instructions`),
}

// scanContent is a defense-in-depth write-time pattern check, not a security boundary.
func scanContent(content string) error {
	for _, re := range injectionPatterns {
		if re.MatchString(content) {
			return errf("memory content rejected: contains a prompt-injection pattern (%s)", re.String())
		}
	}
	return nil
}

// ValidateCandidateContent runs the same defense-in-depth injection scan used by explicit
// memory writes. Automatic candidates still require approval; this check only filters obvious
// prompt-injection payloads before they enter the queue.
func ValidateCandidateContent(content string) error {
	return scanContent(content)
}

// NormalizeCandidateContent applies the existing memory typography and whitespace
// normalization before a model-derived candidate is compared or queued.
func NormalizeCandidateContent(content string) string {
	return normalizeTypography(content)
}

// runeLen counts characters (not bytes) the same way budgets do.
func runeLen(s string) int { return len([]rune(s)) }

func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func contentChars(entries []Entry) int {
	total := 0
	for _, e := range entries {
		total += runeLen(e.Content)
	}
	return total
}
