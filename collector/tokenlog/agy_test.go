package tokenlog

import (
	"encoding/binary"
	"path/filepath"
	"testing"
	"time"
)

func TestAgyDaysDedupesAndSplitsByDay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.jsonl")
	write(t, path, `{"time":"2026-12-01T20:00:00Z","response_id":"r1","usage":{"gen_ai.usage.input_tokens":100,"gen_ai.usage.output_tokens":24,"antigravity.usage.thinking_output_tokens":22,"gen_ai.usage.cache_read.input_tokens":900}}
{"time":"2026-12-01T20:00:00Z","response_id":"r1","usage":{"gen_ai.usage.input_tokens":100,"gen_ai.usage.output_tokens":24,"antigravity.usage.thinking_output_tokens":22,"gen_ai.usage.cache_read.input_tokens":900}}
{"time":"2026-12-02T20:00:00Z","response_id":"r2","usage":{"gen_ai.usage.input_tokens":5,"gen_ai.usage.output_tokens":1}}
`)
	calls, err := ReadAgyCalls(path)
	if err != nil {
		t.Fatal(err)
	}
	days, err := AgyDays(calls, time.UTC, "")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := days["2026-12-01"], (Counts{Input: 100, Output: 24, CacheRead: 900}); got != want {
		t.Errorf("12-01 = %+v, want %+v", got, want)
	}
	if got := days["2026-12-02"].Input; got != 5 {
		t.Errorf("12-02 input = %d", got)
	}
	before, _ := AgyDays(calls, time.UTC, "2026-12-02")
	if _, ok := before["2026-12-02"]; ok || len(before) != 1 {
		t.Errorf("before filter kept %v", before)
	}
}

func TestAgyDaysRejectsContradictions(t *testing.T) {
	bad := []AgyCall{{Time: time.Now(), ResponseID: "r", Usage: map[string]int64{agyOutput: 1, agyThinking: 5}}}
	if _, err := AgyDays(bad, time.UTC, ""); err == nil {
		t.Error("thinking > output was accepted")
	}
	if _, err := AgyDays([]AgyCall{{Time: time.Now()}}, time.UTC, ""); err == nil {
		t.Error("missing response ID was accepted")
	}
}

func TestParseAgyStep(t *testing.T) {
	ts := append(pbVarint(1, 1797199376), pbVarint(2, 943389000)...)
	usage := concat(pbVarint(1, 1532), pbVarint(2, 10010), pbVarint(3, 23), pbVarint(5, 7), pbVarint(6, 24),
		pbBytes(7, []byte("ERYfa")), pbBytes(8, nil), pbVarint(9, 21), pbVarint(10, 2))
	step := concat(pbBytes(1, ts), pbVarint(3, 2), pbBytes(9, usage), pbVarint(11, 1532))
	c, ok, err := parseAgyStep(step)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	want := AgyDBCall{Time: time.Unix(1797199376, 943389000), ResponseID: "ERYfa", Input: 10010, Output: 23, CacheRead: 7, Thinking: 21}
	if c != want {
		t.Errorf("got %+v, want %+v", c, want)
	}
	if _, ok, err := parseAgyStep(concat(pbBytes(1, ts), pbVarint(3, 2))); ok || err != nil {
		t.Errorf("step without a model call: ok=%v err=%v", ok, err)
	}
	noID := concat(pbBytes(1, ts), pbBytes(9, concat(pbVarint(2, 1), pbVarint(3, 1))))
	if _, _, err := parseAgyStep(noID); err == nil {
		t.Error("usage without response ID was accepted")
	}
}

func pbVarint(field, v uint64) []byte {
	b := binary.AppendUvarint(nil, field<<3)
	return binary.AppendUvarint(b, v)
}

func pbBytes(field uint64, v []byte) []byte {
	b := binary.AppendUvarint(nil, field<<3|2)
	b = binary.AppendUvarint(b, uint64(len(v)))
	return append(b, v...)
}

func concat(parts ...[]byte) []byte {
	var b []byte
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}
