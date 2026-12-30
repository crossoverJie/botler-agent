package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/ui"
)

func sizedPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 160, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLocalUserMessageShowsAttachedImage(t *testing.T) {
	app := seededTimelineApp(t, 0, nil)
	attachment := newChatAttachment("paste:1", "Pasted image.png", testPNG(t))
	if attachment == nil {
		t.Fatal("test PNG was rejected as an attachment")
	}
	now := time.Now().UnixMilli()
	user := &chatMessage{
		id:        "local:t1:user",
		createdAt: now,
		role:      "user",
		source:    "desktop",
		taskID:    "t1",
		text:      ui.NewSignal(""),
		done:      ui.NewSignal(true),
		bitmaps:   valueSignal(localChatImages([]chatAttachment{*attachment})),
	}
	reply := &chatMessage{
		id:        "local:t1:assistant",
		createdAt: now + 1,
		role:      "assistant",
		source:    "desktop",
		taskID:    "t1",
		text:      ui.NewSignal("已看到图片"),
		done:      ui.NewSignal(true),
		status:    ui.NewSignal(""),
		revealed:  ui.NewSignal(false),
		bitmaps:   valueSignal([]chatImage{}),
	}
	app.messages.Set([]*chatMessage{user, reply})

	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()
	rect, ok := tester.Find("Pasted image")
	if !ok {
		t.Fatalf("pasted image is not rendered; texts=%v", tester.Texts())
	}
	if rect.W <= 0 || rect.H <= 0 {
		t.Fatalf("pasted image has empty bounds: %+v", rect)
	}
	withinWindow(t, "pasted image", rect, 1180, 780)
	if !tester.HasText("已看到图片") {
		t.Fatalf("reply missing: %v", tester.Texts())
	}
}

func TestTimelineUserImagesLoadFromBackend(t *testing.T) {
	pngData := sizedPNG(t, 640, 360)
	requested := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/images" {
			http.NotFound(w, r)
			return
		}
		requested <- r.URL.Query().Get("path")
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngData)
	}))
	defer server.Close()

	app := seededTimelineApp(t, 0, nil)
	app.client = desktopclient.NewClient(server.URL, "", server.Client())
	app.conn.Set("External backend")
	posted := make(chan func(), 4)
	app.uiPost = func(fn func()) { posted <- fn }
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()

	now := time.Now().UnixMilli()
	app.replaceTimeline(desktopclient.TimelineResponse{
		ArchiveEnabled: true,
		Items: []desktopclient.TimelineItem{
			{ID: "u1", CreatedAt: now, Role: "user", Source: "desktop", Project: "cook", Text: "看看", Images: []string{"cook/photos/shot.png"}},
			{ID: "a1", CreatedAt: now + 1, Role: "assistant", Source: "desktop", Project: "cook", Text: "好的"},
		},
	})
	select {
	case path := <-requested:
		if path != "cook/photos/shot.png" {
			t.Fatalf("requested image path = %q", path)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeline image was not requested from the backend")
	}
	select {
	case fn := <-posted:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("timeline image was not delivered to the view")
	}
	tester.Frame()
	tester.Frame()

	rect, ok := tester.Find("shot.png")
	if !ok {
		t.Fatalf("timeline image is not rendered; texts=%v", tester.Texts())
	}
	if rect.W <= 0 || rect.H <= 0 {
		t.Fatalf("timeline image has empty bounds: %+v", rect)
	}
	withinWindow(t, "timeline image", rect, 1180, 780)

	// Clicking the image opens it enlarged in a lightbox.
	if err := tester.Click("shot.png"); err != nil {
		t.Fatalf("click image: %v", err)
	}
	tester.Frame()
	enlarged, ok := tester.Find("Enlarged shot.png")
	if !ok {
		t.Fatalf("clicking the image did not open the preview; texts=%v", tester.Texts())
	}
	if enlarged.W <= rect.W || enlarged.H <= rect.H {
		t.Fatalf("preview image is not enlarged: card=%+v preview=%+v", rect, enlarged)
	}
	withinWindow(t, "enlarged image", enlarged, 1180, 780)
	if !tester.HasText("Close") {
		t.Fatalf("preview close button missing: %v", tester.Texts())
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if _, ok := tester.Find("Enlarged shot.png"); ok {
		t.Fatal("Escape did not close the image preview")
	}
	// The Close button closes it as well.
	if err := tester.Click("shot.png"); err != nil {
		t.Fatalf("click image again: %v", err)
	}
	tester.Frame()
	if err := tester.Click("Close"); err != nil {
		t.Fatalf("click Close: %v", err)
	}
	tester.Frame()
	if _, ok := tester.Find("Enlarged shot.png"); ok {
		t.Fatal("Close did not close the image preview")
	}
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Errorf("untracked reads: %v", untracked)
	}
}

func TestTimelineAssistantImagesLoadAndRender(t *testing.T) {
	pngData := testPNG(t)
	requested := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/images" {
			http.NotFound(w, r)
			return
		}
		requested <- r.URL.Query().Get("path")
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngData)
	}))
	defer server.Close()

	app := seededTimelineApp(t, 0, nil)
	app.client = desktopclient.NewClient(server.URL, "", server.Client())
	app.conn.Set("External backend")
	posted := make(chan func(), 4)
	app.uiPost = func(fn func()) { posted <- fn }
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()

	now := time.Now().UnixMilli()
	app.replaceTimeline(desktopclient.TimelineResponse{
		ArchiveEnabled: true,
		Items: []desktopclient.TimelineItem{
			{ID: "u1", CreatedAt: now, Role: "user", Source: "desktop", Project: "cook", Text: "画个图"},
			{ID: "a1", CreatedAt: now + 1, Role: "assistant", Source: "desktop", Project: "cook", Text: "", Images: []string{"/data/cook/chart.png"}},
		},
	})
	select {
	case path := <-requested:
		if path != "/data/cook/chart.png" {
			t.Fatalf("requested image path = %q", path)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("assistant image was not requested from the backend")
	}
	select {
	case fn := <-posted:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("assistant image was not delivered to the view")
	}
	tester.Frame()
	tester.Frame()

	rect, ok := tester.Find("chart.png")
	if !ok {
		t.Fatalf("assistant image is not rendered; texts=%v", tester.Texts())
	}
	if rect.W <= 0 || rect.H <= 0 {
		t.Fatalf("assistant image has empty bounds: %+v", rect)
	}
	withinWindow(t, "assistant image", rect, 1180, 780)
}

func TestFinishTaskLoadsReplyImages(t *testing.T) {
	pngData := testPNG(t)
	requested := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/images" {
			http.NotFound(w, r)
			return
		}
		requested <- r.URL.Query().Get("path")
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngData)
	}))
	defer server.Close()

	app := seededTimelineApp(t, 0, nil)
	app.client = desktopclient.NewClient(server.URL, "", server.Client())
	app.conn.Set("External backend")
	posted := make(chan func(), 4)
	app.uiPost = func(fn func()) { posted <- fn }
	assistant := &chatMessage{
		id:       "local:task-1:assistant",
		role:     "assistant",
		source:   "desktop",
		taskID:   "task-1",
		text:     ui.NewSignal(""),
		done:     ui.NewSignal(false),
		status:   ui.NewSignal(""),
		revealed: ui.NewSignal(false),
		bitmaps:  valueSignal([]chatImage{}),
	}
	app.messages.Set([]*chatMessage{assistant})
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()

	app.pending["task-1"] = assistant
	app.finishTask(desktopclient.TaskSnapshot{
		TaskID: "task-1", Status: "completed", Text: "", Images: []string{"/data/cook/chart.png"},
	}, assistant)
	select {
	case <-requested:
	case <-time.After(5 * time.Second):
		t.Fatal("reply image was not requested from the backend")
	}
	select {
	case fn := <-posted:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("reply image was not delivered to the view")
	}
	tester.Frame()
	tester.Frame()
	if _, ok := tester.Find("chart.png"); !ok {
		t.Fatalf("reply image is not rendered; texts=%v", tester.Texts())
	}
	if got := assistant.text.Peek(); got != "" {
		t.Fatalf("image-only reply text = %q, want empty", got)
	}
}

func TestFetchMessageImageHandlesHTTPSURLs(t *testing.T) {
	pngData := testPNG(t)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chart.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngData)
		default:
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("not an image"))
		}
	}))
	defer server.Close()
	oldClient := messageImageHTTPClient
	messageImageHTTPClient = server.Client()
	t.Cleanup(func() { messageImageHTTPClient = oldClient })

	app := seededTimelineApp(t, 0, nil)
	raw, err := app.fetchMessageImage(nil, server.URL+"/chart.png")
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != string(pngData) {
		t.Fatalf("remote image bytes differ")
	}
	if _, err := app.fetchMessageImage(nil, server.URL+"/notes.txt"); err == nil {
		t.Fatal("a non-image remote response must be rejected")
	}
}
