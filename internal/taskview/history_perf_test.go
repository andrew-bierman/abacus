package taskview

import (
	"strings"
	"testing"
	"time"
)

func TestClipUTF8AndZeroAllocASCIIFastPath(t *testing.T) {
	if got := clip("short", 10); got != "short" {
		t.Fatalf("clip(short) = %q", got)
	}
	if got := clip("abcdef", 5); got != "abcd…" {
		t.Fatalf("clip(abcdef, 5) = %q, want abcd…", got)
	}
	if got := clip("日本語テスト文字列", 5); got != "日本語テ…" {
		t.Fatalf("clip(japanese, 5) = %q, want 日本語テ…", got)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		_ = clip("short ascii string", 40)
	}); allocs != 0 {
		t.Fatalf("clip fast path allocated %.0f times, want 0", allocs)
	}
	if got := clip("ab\xffcd", 4); got != "ab\ufffd…" {
		t.Fatalf("clip(invalid utf8, 4) = %q, want ab\ufffd…", got)
	}
}

func TestParseHistoryFastPathAndNullTrim(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	rep, err := ParseHistory([]byte("  \n null \t "), "ac-1", 10, now)
	if err != nil || len(rep.Events) != 0 {
		t.Fatalf("null history failed: err=%v len=%d", err, len(rep.Events))
	}
	raw := []byte(`[{"event_type":"comment","actor":"alice","new_value":null,"comment":"plain note","created_at":"2026-12-08T11:00:00Z"},{"event_type":"update","actor":"bob","new_value":"{\"priority\":1,\"title\":\"hi\"}","created_at":"2026-12-08T11:30:00Z"}]`)
	rep, err = ParseHistory(raw, "ac-1", 10, now)
	if err != nil || len(rep.Events) != 2 {
		t.Fatalf("ParseHistory failed: err=%v events=%v", err, rep.Events)
	}
	if !strings.Contains(rep.Events[0].Detail, `priority=1 title="hi"`) {
		t.Fatalf("unexpected update detail: %q", rep.Events[0].Detail)
	}
	if rep.Events[1].Detail != "plain note" {
		t.Fatalf("unexpected comment detail: %q", rep.Events[1].Detail)
	}
	raw = []byte(`[{"event_type":"update","actor":"bob","new_value":" {\"priority\":1,\"title\":\"hi\"}","created_at":"2026-12-08T11:30:00Z"}]`)
	rep, err = ParseHistory(raw, "ac-1", 10, now)
	if err != nil || len(rep.Events) != 1 {
		t.Fatalf("ParseHistory failed: err=%v events=%v", err, rep.Events)
	}
	if rep.Events[0].Detail != `priority=1 title="hi"` {
		t.Fatalf("unexpected leading-space update detail: %q", rep.Events[0].Detail)
	}
}
