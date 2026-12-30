package identity

import (
	"strings"
	"testing"
)

func TestSessionKeyIsolation(t *testing.T) {
	dm := Identity{Channel: "telegram", ConversationID: "42", PrincipalID: "42"}
	if got := dm.SessionKey(); got != "telegram:dm:42" {
		t.Fatalf("telegram dm key = %q", got)
	}
	wx := Identity{Channel: "wechat", ConversationID: "wxid_a", PrincipalID: "wxid_a"}
	if got := wx.SessionKey(); got != "wechat:dm:wxid_a" {
		t.Fatalf("wechat dm key = %q", got)
	}
	desktop := Identity{Channel: "desktop", ConversationID: "main", PrincipalID: "owner"}
	if got := desktop.SessionKey(); got != "desktop:dm:main" {
		t.Fatalf("desktop dm key = %q", got)
	}
	if got := (Identity{Channel: "cli", PrincipalID: "local"}).SessionKey(); got != "" {
		t.Fatalf("cli must not have an IM session key, got %q", got)
	}
	if got := (Identity{Channel: "scheduler"}).SessionKey(); got != "" {
		t.Fatalf("scheduler must not have an IM session key, got %q", got)
	}
	if got := (Identity{Channel: "telegram"}).SessionKey(); got != "" {
		t.Fatalf("missing conversation id must fail closed, got %q", got)
	}
}

func TestSessionKeySanitizesUnsafeComponents(t *testing.T) {
	evil := Identity{Channel: "telegram", ConversationID: "../../etc/passwd", PrincipalID: "1"}
	key := evil.SessionKey()
	if key == "" {
		t.Fatal("expected a hashed key")
	}
	if strings.ContainsAny(key, "/\\") || strings.Contains(key, "..") {
		t.Fatalf("session key must not contain path characters: %q", key)
	}
	if key != evil.SessionKey() {
		t.Fatal("hashed key must be deterministic")
	}
}

func TestIsComplete(t *testing.T) {
	if !(Identity{Channel: "telegram", ConversationID: "42", PrincipalID: "7"}).IsComplete() {
		t.Fatal("complete telegram dm identity rejected")
	}
	if (Identity{Channel: "telegram", ConversationID: "42"}).IsComplete() {
		t.Fatal("missing principal id must not be complete")
	}
	if !(Identity{Channel: "cli", PrincipalID: "local"}).IsComplete() {
		t.Fatal("cli identity should be complete")
	}
	if !(Identity{Channel: "desktop", ConversationID: "main", PrincipalID: "owner"}).IsComplete() {
		t.Fatal("desktop identity should be complete")
	}
}
