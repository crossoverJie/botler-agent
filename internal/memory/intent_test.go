package memory

import "testing"

func TestClassifyIntent(t *testing.T) {
	cases := []struct {
		msg    string
		images bool
		want   Intent
	}{
		{"记一下", false, IntentNone},      // existing data task message
		{"帮我记一笔账", false, IntentNone},   // data operation, not memory
		{"记一笔，买了香蕉", false, IntentNone}, // data operation
		{"你好", false, IntentNone},
		{"记住我喜欢简洁回复", false, IntentPure},
		{"请记住我的生日是 5 月 1 日", false, IntentPure},
		{"以后都回复简短一点", false, IntentPure},
		{"忘掉我喜欢咖啡这件事", false, IntentPure},
		{"remember that I prefer concise replies", false, IntentPure},
		{"记住 X，顺便记一笔账", false, IntentMixed},
		{"记住这句话，然后帮我查一下这个月账单", false, IntentMixed},
		{"以后用 X 把账导出", false, IntentMixed},
		{"以后用中文回复我", false, IntentPure},
		{"记住我住在上海", true, IntentMixed}, // image must not be swallowed
		{"今天天气不错", true, IntentNone},
	}
	for _, c := range cases {
		if got := ClassifyIntent(c.msg, c.images); got != c.want {
			t.Errorf("ClassifyIntent(%q, images=%v) = %v, want %v", c.msg, c.images, got, c.want)
		}
	}
}

func TestHasExplicitIntent(t *testing.T) {
	if HasExplicitIntent("帮我记一笔账") {
		t.Fatal("data logging must not be an explicit memory intent")
	}
	if !HasExplicitIntent("请记住：我喜欢茶") {
		t.Fatal("记住 must be explicit")
	}
}
