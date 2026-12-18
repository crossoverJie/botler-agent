package reflection

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/crossoverJie/botler-agent/internal/memory"
)

var (
	errInvalidKind      = errors.New("invalid candidate kind")
	errInvalidProject   = errors.New("invalid candidate project")
	errInvalidContent   = errors.New("invalid candidate content")
	errInvalidEvidence  = errors.New("evidence is not verbatim in the delivered text")
	errInvalidRationale = errors.New("invalid candidate rationale")
	errSensitive        = errors.New("candidate contains a sensitive category")
)

const (
	maxCandidateContent   = 500
	maxCandidateEvidence  = 300
	maxCandidateRationale = 160
)

var (
	secretValueRe      = regexp.MustCompile(`(?i)(?:\bsk-[a-z0-9_-]{8,}|\bgh[pousr]_[a-z0-9]{8,}|\bBearer\s+\S+|(?:password|passwd|pwd|api[_ -]?key|access[_ -]?token|secret|seed phrase|recovery phrase)\s*[:=]\s*\S+|(?:密码|口令|密钥|令牌|验证码)\s*[:：=是为]\s*\S+)`)
	sensitiveMemoryRes = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(?:password|passcode|api[_ -]?key|access[_ -]?token|secret|authorization|credential)\b|密码|口令|密钥|令牌|验证码|私钥`),
		regexp.MustCompile(`(?i)(?:home address|street address|postal code|gps|latitude|longitude|coordinates)|家庭住址|详细地址|门牌号|邮政编码|经纬度|定位坐标`),
		regexp.MustCompile(`(?i)\b(?:diagnosis|medical record|prescription|blood pressure|allerg\w*|pregnan\w*|hiv|cancer|disease)\b|诊断|病历|处方|血压|过敏|怀孕|疾病|癌`),
		regexp.MustCompile(`(?i)\b(?:spouse|marriage|girlfriend|boyfriend|dating|divorce)\b|配偶|婚姻|恋爱|女友|男友|离婚|家庭成员`),
		regexp.MustCompile(`(?i)\b(?:passport number|national id|social security|ssn|driver.?s license)\b|身份证|护照号|社保号|驾驶证`),
	}
	temporaryRe  = regexp.MustCompile(`(?i)\b(?:for now|temporary|temporarily|this time only|only this once|just today|yesterday|today)\b|暂时|临时|仅本次|只此一次|今天|昨天|刚才|这次|本次`)
	imperativeRe = regexp.MustCompile(`(?i)(?:以后必须|以后要|必须|务必|不要|禁止|请记住|记住[：:]|\b(?:always|never|must|should|please|do not|don't|remember to)\b)`)
	dateEventRe  = regexp.MustCompile(`(?i)(?:20\d{2}[-/]\d{1,2}[-/]\d{1,2}|\d{1,2}月\d{1,2}日).*(?:完成|发生|提交|更新|运行|达成|completed|finished|submitted|updated|ran)|(?:完成|发生|提交|更新|运行|达成|completed|finished|submitted|updated|ran).*(?:20\d{2}[-/]\d{1,2}[-/]\d{1,2}|\d{1,2}月\d{1,2}日)`)
)

func hasDisallowedControls(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func runeLength(s string) int { return len([]rune(s)) }

func containsAnyText(haystack string, needles ...string) bool {
	for _, needle := range needles {
		if needle != "" && strings.Contains(haystack, needle) {
			return true
		}
	}
	return false
}

func validateCandidate(snapshot Snapshot, raw ReviewCandidate) (ReviewCandidate, error) {
	if hasDisallowedControls(string(raw.Kind)) || hasDisallowedControls(raw.Project) ||
		hasDisallowedControls(raw.Content) || hasDisallowedControls(raw.Evidence) ||
		hasDisallowedControls(raw.Rationale) {
		return ReviewCandidate{}, errInvalidContent
	}
	kind := CandidateKind(strings.TrimSpace(string(raw.Kind)))
	if kind != CandidateMemory && kind != CandidateProjectLesson {
		return ReviewCandidate{}, errInvalidKind
	}
	project := strings.TrimSpace(raw.Project)
	if kind == CandidateProjectLesson {
		if snapshot.Project == "" || project != snapshot.Project {
			return ReviewCandidate{}, errInvalidProject
		}
	} else if project != "" && (snapshot.Project == "" || project != snapshot.Project) {
		return ReviewCandidate{}, errInvalidProject
	}

	content := strings.TrimSpace(raw.Content)
	if kind == CandidateProjectLesson {
		content = strings.TrimSpace(strings.TrimPrefix(content, "- "))
	} else if strings.HasPrefix(content, "- ") || strings.HasPrefix(content, "* ") {
		return ReviewCandidate{}, errInvalidContent
	}
	content = memory.NormalizeCandidateContent(content)
	if content == "" || runeLength(content) > maxCandidateContent {
		return ReviewCandidate{}, errInvalidContent
	}
	if containsAnyText(content, "[truncated]") {
		return ReviewCandidate{}, errInvalidContent
	}
	if err := memory.ValidateCandidateContent(content); err != nil {
		return ReviewCandidate{}, errInvalidContent
	}
	if secretValueRe.MatchString(content) || secretValueRe.MatchString(raw.Evidence) || secretValueRe.MatchString(raw.Rationale) {
		return ReviewCandidate{}, errSensitive
	}
	if dateEventRe.MatchString(content) {
		return ReviewCandidate{}, errInvalidContent
	}
	if temporaryRe.MatchString(content) {
		return ReviewCandidate{}, errInvalidContent
	}
	for _, re := range sensitiveMemoryRes {
		if re.MatchString(content) {
			return ReviewCandidate{}, errSensitive
		}
	}
	if kind == CandidateMemory {
		if imperativeRe.MatchString(content) {
			return ReviewCandidate{}, errInvalidContent
		}
	}

	evidence := raw.Evidence
	if runeLength(strings.TrimSpace(evidence)) < 2 || runeLength(evidence) > maxCandidateEvidence {
		return ReviewCandidate{}, errInvalidEvidence
	}
	if containsAnyText(evidence, "[truncated]") {
		return ReviewCandidate{}, errInvalidEvidence
	}
	if !strings.Contains(snapshot.UserText, evidence) && !strings.Contains(snapshot.ReplyText, evidence) {
		return ReviewCandidate{}, errInvalidEvidence
	}

	rationale := strings.TrimSpace(raw.Rationale)
	if rationale == "" || runeLength(rationale) > maxCandidateRationale || hasDisallowedControls(rationale) {
		return ReviewCandidate{}, errInvalidRationale
	}
	if err := memory.ValidateCandidateContent(rationale); err != nil {
		return ReviewCandidate{}, errInvalidRationale
	}
	if temporaryRe.MatchString(rationale) {
		return ReviewCandidate{}, errInvalidRationale
	}
	for _, re := range sensitiveMemoryRes {
		if re.MatchString(rationale) {
			return ReviewCandidate{}, errSensitive
		}
	}
	return ReviewCandidate{
		Kind:      kind,
		Project:   project,
		Content:   content,
		Evidence:  evidence,
		Rationale: rationale,
	}, nil
}

func reflectionReason(rationale string) string {
	reason := "Reflection: " + strings.TrimSpace(rationale)
	r := []rune(reason)
	if len(r) <= 200 {
		return reason
	}
	return string(r[:199]) + "…"
}
