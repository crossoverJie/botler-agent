package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.Set(x, y, color.RGBA{R: 200, G: 120, B: 80, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pasteTestApp(t *testing.T) (*desktopApp, *ui.Tester) {
	t.Helper()
	app := seededTimelineApp(t, 0, twoTurns())
	app.client = desktopclient.NewClient("http://127.0.0.1:1", "", nil)
	app.conn.Set("External backend")
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if err := tester.Focus("Message Botler"); err != nil {
		t.Fatal(err)
	}
	return app, tester
}

func TestComposerPasteClipboardImageAttachesIt(t *testing.T) {
	app, tester := pasteTestApp(t)
	data := testPNG(t)
	tester.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, data))))

	tester.Command("paste")
	tester.Frame()

	items := app.attachments.Peek()
	if len(items) != 1 {
		t.Fatalf("attachments = %d, want 1", len(items))
	}
	if items[0].name != "Pasted image.png" || items[0].mimeType != "image/png" {
		t.Errorf("attachment = %q (%s), want pasted PNG", items[0].name, items[0].mimeType)
	}
	if !bytes.Equal(items[0].data, data) {
		t.Errorf("attachment data was altered")
	}
	if items[0].thumb == nil {
		t.Errorf("attachment has no thumbnail")
	}
	if app.draft.Peek() != "" {
		t.Errorf("draft = %q, want empty after an image paste", app.draft.Peek())
	}
	if !tester.HasText("Pasted image.png") {
		t.Errorf("pasted attachment is not shown in the composer: %v", tester.Texts())
	}
}

func TestComposerPasteClipboardImageFilesAttachesImagesOnly(t *testing.T) {
	app, tester := pasteTestApp(t)
	dir := t.TempDir()
	imagePath := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(imagePath, testPNG(t), 0o600); err != nil {
		t.Fatal(err)
	}
	textPath := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(textPath, []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := transfer.FileData(imagePath, textPath)
	if err != nil {
		t.Fatal(err)
	}
	tester.SetClipboardData(data)

	tester.Command("paste")
	tester.Frame()

	items := app.attachments.Peek()
	if len(items) != 1 {
		t.Fatalf("attachments = %d, want 1", len(items))
	}
	if items[0].name != "shot.png" || items[0].path != imagePath || items[0].mimeType != "image/png" {
		t.Errorf("attachment = %+v, want the copied image file", items[0])
	}
}

func TestComposerPasteTextStillInsertsText(t *testing.T) {
	app, tester := pasteTestApp(t)
	tester.SetClipboard("hello from clipboard")

	tester.Command("paste")
	tester.Frame()

	if got := app.draft.Peek(); got != "hello from clipboard" {
		t.Errorf("draft = %q, want the pasted text", got)
	}
	if items := app.attachments.Peek(); len(items) != 0 {
		t.Errorf("attachments = %d, want none for a text paste", len(items))
	}
}

func TestComposerPasteEmptyClipboardAddsNothing(t *testing.T) {
	app, tester := pasteTestApp(t)

	tester.Command("paste")
	tester.Frame()

	if items := app.attachments.Peek(); len(items) != 0 {
		t.Errorf("attachments = %d, want none for an empty clipboard", len(items))
	}
	if got := app.draft.Peek(); got != "" {
		t.Errorf("draft = %q, want empty", got)
	}
}

func TestComposerPasteImageOfferedAsPixelsAndFileAttachesOnce(t *testing.T) {
	app, tester := pasteTestApp(t)
	dir := t.TempDir()
	imagePath := filepath.Join(dir, "temp-copy.png")
	if err := os.WriteFile(imagePath, testPNG(t), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := transfer.FileData(imagePath)
	if err != nil {
		t.Fatal(err)
	}
	// WeChat-style clipboard: PNG pixels and a file URL to the same image.
	items := []transfer.Item{transfer.NewItem(transfer.Bytes(transfer.PNG, testPNG(t)))}
	items = append(items, files.Items()...)
	tester.SetClipboardData(transfer.New(items...))

	tester.Command("paste")
	tester.Frame()

	itemsGot := app.attachments.Peek()
	if len(itemsGot) != 1 {
		t.Fatalf("attachments = %d, want 1: %+v", len(itemsGot), itemsGot)
	}
	if itemsGot[0].name != "Pasted image.png" {
		t.Errorf("attachment = %q, want the pasted pixels", itemsGot[0].name)
	}
}
