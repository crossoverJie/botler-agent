package reflection

import (
	"regexp"
	"strings"

	"github.com/crossoverJie/botler-agent/internal/runner"
)

var correctionPatterns = []*regexp.Regexp{
	regexp.MustCompile(`不是这样|不是这个意思|理解错了?|搞错了?|说错了?|写错了?|做错了?|不对[，,]\s*(?:应该|要|请|你|我|改|重新)`),
	regexp.MustCompile(`(?i)\bnot what i (?:meant|asked|wanted)\b`),
	regexp.MustCompile(`(?i)\bthat(?:'s| is) not (?:right|correct|what)\b`),
	regexp.MustCompile(`(?i)\byou (?:misunderstood|got (?:it|that) wrong|are wrong)\b`),
	regexp.MustCompile(`(?i)\bno,?\s+i meant\b`),
}

// IsUserCorrection is intentionally conservative: it only decides whether a post-delivery model
// review is worth paying for. The reviewer still has to produce verbatim evidence.
func IsUserCorrection(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	for _, re := range correctionPatterns {
		if re.MatchString(text) {
			return true
		}
	}
	return false
}

// RunFailedThenSucceeded requires a real failed run followed later by a real successful run in
// invocation order. Missing structured outcomes and precondition rejections are never inferred.
func RunFailedThenSucceeded(observations []runner.RunObservation) bool {
	failed := false
	for _, obs := range observations {
		switch obs.Outcome {
		case "failure":
			failed = true
		case "success":
			if failed {
				return true
			}
		}
	}
	return false
}

func chooseSignal(signals []Signal) Signal {
	for _, preferred := range []Signal{
		SignalUserCorrection,
		SignalAutoFixed,
		SignalRunFailedThenSucceed,
		SignalPeriodicSample,
	} {
		for _, s := range signals {
			if s == preferred {
				return preferred
			}
		}
	}
	return ""
}
