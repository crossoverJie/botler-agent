package conversation

import "testing"

func TestTimelineBeforeMergesSourcesAndPages(t *testing.T) {
	archiveTestConfig(t, true)
	turns := []struct {
		session string
		turn    Turn
	}{
		{"telegram:dm:1", Turn{TS: 1000, User: "tg user", Assistant: "tg reply", TaskID: "t1", Source: "telegram", Status: "success"}},
		{"desktop:dm:main", Turn{TS: 2000, User: "desktop user", Assistant: "desktop reply", TaskID: "t2", Source: "desktop", Status: "success"}},
		{"wechat:dm:2", Turn{TS: 3000, User: "wechat user", Assistant: "wechat reply", TaskID: "t3", Source: "wechat", Status: "auto-fixed"}},
	}
	for _, entry := range turns {
		if err := AppendTurn(entry.session, entry.turn, 5); err != nil {
			t.Fatal(err)
		}
	}

	first, err := TimelineBefore("", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 2 || !first.HasMore || first.NextCursor == "" {
		t.Fatalf("unexpected first page: %+v", first)
	}
	if first.Items[0].Role != "user" || first.Items[0].Text != "wechat user" ||
		first.Items[1].Role != "assistant" || first.Items[1].Text != "wechat reply" {
		t.Fatalf("first page is not chronological: %+v", first.Items)
	}
	if first.Items[0].Source != "wechat" || first.Items[0].TaskID != "t3" || first.Items[0].Status != "auto-fixed" {
		t.Fatalf("archive metadata missing from timeline: %+v", first.Items[0])
	}

	second, err := TimelineBefore(first.NextCursor, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Items) != 2 || second.Items[0].Text != "desktop user" || second.Items[1].Text != "desktop reply" {
		t.Fatalf("unexpected second page: %+v", second.Items)
	}
	if second.Items[0].ID == first.Items[0].ID || second.Items[0].CreatedAt >= first.Items[0].CreatedAt {
		t.Fatalf("cursor page did not move strictly older: first=%+v second=%+v", first.Items, second.Items)
	}

	third, err := TimelineBefore(second.NextCursor, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(third.Items) != 2 || third.Items[0].Source != "telegram" || third.HasMore {
		t.Fatalf("unexpected final page: %+v", third)
	}
}

func TestTimelineRejectsMalformedCursor(t *testing.T) {
	archiveTestConfig(t, true)
	if _, err := TimelineBefore("not-a-cursor", 10); err == nil {
		t.Fatal("malformed cursor must fail")
	}
}

func TestTimelineDerivesSourceFromArchiveHeader(t *testing.T) {
	archiveTestConfig(t, true)
	if err := AppendTurn("telegram:dm:header", Turn{
		TS: 10, User: "hello", Assistant: "world", TaskID: "task", Status: "success",
	}, 5); err != nil {
		t.Fatal(err)
	}
	page, err := TimelineBefore("", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.Items[0].Source != "telegram" || page.Items[1].Source != "telegram" {
		t.Fatalf("archive header source was not used: %+v", page.Items)
	}
}

func TestTimelineKeepsImageOnlyUserTurns(t *testing.T) {
	archiveTestConfig(t, true)
	err := AppendTurn("desktop:dm:main", Turn{
		TS: 1000, User: "", UserImages: []string{"cook/photos/a.png", "cook/photos/b.png"},
		Assistant: "saved", TaskID: "t1", Source: "desktop", Status: "success",
	}, 5)
	if err != nil {
		t.Fatal(err)
	}
	page, err := TimelineBefore("", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("items = %+v, want a user and an assistant item", page.Items)
	}
	if page.Items[0].Role != "user" || page.Items[0].Text != "" {
		t.Fatalf("image-only user item = %+v", page.Items[0])
	}
	if len(page.Items[0].Images) != 2 || page.Items[0].Images[0] != "cook/photos/a.png" || page.Items[0].Images[1] != "cook/photos/b.png" {
		t.Fatalf("user images = %v", page.Items[0].Images)
	}
}

func TestNormalizeTurnKeepsSanitizedUserImages(t *testing.T) {
	archiveTestConfig(t, true)
	turn, ok := normalizeTurn(Turn{UserImages: []string{" cook/photos/a.png ", "", "cook/photos/a.png", "cook/photos/b.png"}})
	if !ok {
		t.Fatal("image-only turn must be kept")
	}
	if len(turn.UserImages) != 2 || turn.UserImages[0] != "cook/photos/a.png" || turn.UserImages[1] != "cook/photos/b.png" {
		t.Fatalf("normalized images = %v", turn.UserImages)
	}
}

func TestTimelineKeepsAssistantImages(t *testing.T) {
	archiveTestConfig(t, true)
	err := AppendTurn("desktop:dm:main", Turn{
		TS: 1000, User: "画个图", Assistant: "", AssistantImages: []string{"/data/cook/chart.png", "https://example.com/a.png"},
		TaskID: "t1", Source: "desktop", Status: "success",
	}, 5)
	if err != nil {
		t.Fatal(err)
	}
	page, err := TimelineBefore("", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("items = %+v, want a user and an assistant item", page.Items)
	}
	reply := page.Items[1]
	if reply.Role != "assistant" || reply.Text != "" || len(reply.Images) != 2 ||
		reply.Images[0] != "/data/cook/chart.png" || reply.Images[1] != "https://example.com/a.png" {
		t.Fatalf("assistant image item = %+v", reply)
	}
}

func TestNormalizeTurnKeepsAssistantImages(t *testing.T) {
	archiveTestConfig(t, true)
	turn, ok := normalizeTurn(Turn{AssistantImages: []string{" /data/cook/chart.png ", "/data/cook/chart.png"}})
	if !ok {
		t.Fatal("image-only assistant turn must be kept")
	}
	if len(turn.AssistantImages) != 1 || turn.AssistantImages[0] != "/data/cook/chart.png" {
		t.Fatalf("normalized assistant images = %v", turn.AssistantImages)
	}
}

func TestTimelineCarriesTurnDurationOnAssistantReply(t *testing.T) {
	archiveTestConfig(t, true)
	if err := AppendTurn("desktop:dm:main", Turn{
		TS: 1000, User: "记一下", Assistant: "已记账", TaskID: "t1",
		Source: "desktop", Status: "success", DurationMs: 12_400,
	}, 5); err != nil {
		t.Fatal(err)
	}
	page, err := TimelineBefore("", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("items = %+v, want user and assistant", page.Items)
	}
	if page.Items[0].DurationMs != 0 {
		t.Errorf("user item duration = %d, want 0", page.Items[0].DurationMs)
	}
	if page.Items[1].Role != "assistant" || page.Items[1].DurationMs != 12_400 {
		t.Fatalf("assistant item = %+v, want duration 12400", page.Items[1])
	}
}

func TestTimelineShowsFailedTurnWithEmptyAssistant(t *testing.T) {
	archiveTestConfig(t, true)
	if err := AppendTurn("desktop:dm:main", Turn{
		TS: 1000, User: "记一下", Assistant: "", TaskID: "t1",
		Source: "desktop", Status: "cancelled",
	}, 5); err != nil {
		t.Fatal(err)
	}
	page, err := TimelineBefore("", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("items = %+v, want an abnormal turn to keep its assistant marker", page.Items)
	}
	if page.Items[1].Role != "assistant" || page.Items[1].Status != "cancelled" {
		t.Fatalf("assistant marker = %+v, want status cancelled", page.Items[1])
	}
}
