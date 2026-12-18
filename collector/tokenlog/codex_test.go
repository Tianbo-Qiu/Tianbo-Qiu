package tokenlog

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestScanCodexCountsEachResponse(t *testing.T) {
	root := t.TempDir()
	ev := func(ts string, total, last string) string {
		return `{"timestamp":"` + ts + `","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":` + total + `,"last_token_usage":` + last + `}}}` + "\n"
	}
	u := func(in, cached, out int) string {
		return `{"input_tokens":` + itoa(in) + `,"cached_input_tokens":` + itoa(cached) + `,"cache_write_input_tokens":0,"output_tokens":` + itoa(out) + `,"reasoning_output_tokens":0,"total_tokens":` + itoa(in+out) + `}`
	}
	log := `{"timestamp":"2026-12-01T20:00:00Z","type":"session_meta","payload":{"id":"s1"}}` + "\n" +
		`{"timestamp":"2026-12-01T20:00:01Z","type":"event_msg","payload":{"type":"token_count","info":null}}` + "\n" +
		ev("2026-12-01T20:00:02Z", u(100, 40, 5), u(100, 40, 5)) +
		ev("2026-12-01T20:00:03Z", u(100, 40, 5), u(100, 40, 5)) + // repeat, no new response
		ev("2026-12-01T20:00:04Z", u(300, 140, 15), u(200, 100, 10)) +
		// compaction reset the running total; this response still counts
		ev("2026-12-01T20:00:05Z", u(50, 0, 2), u(50, 0, 2))
	write(t, filepath.Join(root, "2026", "12", "01", "rollout-a.jsonl"), log)

	days, err := ScanCodex(root, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	want := Counts{Input: 60 + 100 + 50, CacheRead: 40 + 100, Output: 5 + 10 + 2}
	if got := days["2026-12-01"]; got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestScanCodexMissingDir(t *testing.T) {
	days, err := ScanCodex(filepath.Join(t.TempDir(), "nope"), time.UTC)
	if err != nil || len(days) != 0 {
		t.Errorf("days=%v err=%v", days, err)
	}
}

func TestScanCodexRejectsChangedFormat(t *testing.T) {
	root := t.TempDir()
	bad := `{"timestamp":"2026-12-01T20:00:02Z","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":10,"cached_input_tokens":50,"output_tokens":1,"total_tokens":11},"last_token_usage":{"input_tokens":10,"cached_input_tokens":50,"output_tokens":1,"total_tokens":11}}}}` + "\n"
	write(t, filepath.Join(root, "r.jsonl"), bad)
	if _, err := ScanCodex(root, time.UTC); err == nil {
		t.Error("cached > input was accepted")
	}
}

func itoa(n int) string { return fmt.Sprint(n) }
