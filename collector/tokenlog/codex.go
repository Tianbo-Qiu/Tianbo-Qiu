package tokenlog

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Codex writes one JSONL "rollout" per session under ~/.codex/sessions
// (YYYY/MM/DD/rollout-*.jsonl). After each model response it logs a
// token_count event carrying two usage objects:
//
//   - last_token_usage: that response alone
//   - total_token_usage: the session's running total
//
// The running total is not a safe sum: Codex resets it when it compacts the
// conversation. So each response is counted from last_token_usage. Codex also
// repeats a token_count event without a new response; those repeat the
// previous running total exactly and are skipped.
//
// input_tokens includes cached_input_tokens (OpenAI's convention), so the
// cached part is subtracted to get uncached input. output_tokens already
// includes reasoning tokens.

type codexLine struct {
	Timestamp time.Time `json:"timestamp"`
	Payload   struct {
		Type string `json:"type"`
		Info *struct {
			Total codexUsage `json:"total_token_usage"`
			Last  codexUsage `json:"last_token_usage"`
		} `json:"info"`
	} `json:"payload"`
}

type codexUsage struct {
	Input      int64 `json:"input_tokens"`
	Cached     int64 `json:"cached_input_tokens"`
	CacheWrite int64 `json:"cache_write_input_tokens"`
	Output     int64 `json:"output_tokens"`
	Reasoning  int64 `json:"reasoning_output_tokens"`
	Total      int64 `json:"total_tokens"`
}

func (u codexUsage) counts() Counts {
	return Counts{Input: u.Input - u.Cached, Output: u.Output, CacheWrite: u.CacheWrite, CacheRead: u.Cached}
}

// ScanCodex reads every rollout under root and returns token counts per day
// in loc. A missing root returns no days and no error.
func ScanCodex(root string, loc *time.Location) (map[string]Counts, error) {
	days := map[string]Counts{}
	// A forked or copied session could repeat earlier events in a new file;
	// the same event (time and usage) counts once.
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && path == root {
				return fs.SkipAll
			}
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		return scanRollout(f, loc, days, seen)
	})
	return days, err
}

func scanRollout(r io.Reader, loc *time.Location, days map[string]Counts, seen map[string]bool) error {
	br := bufio.NewReader(r)
	var prev *codexUsage
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 && bytes.Contains(line, []byte(`"token_count"`)) {
			var l codexLine
			if json.Unmarshal(line, &l) == nil && l.Payload.Type == "token_count" && l.Payload.Info != nil && !l.Timestamp.IsZero() {
				info := l.Payload.Info
				if prev == nil || info.Total != *prev {
					if err := checkCodex(info.Last); err != nil {
						return err
					}
					key := l.Timestamp.UTC().Format(time.RFC3339Nano) + string(mustJSON(info.Last))
					if !seen[key] {
						seen[key] = true
						day := l.Timestamp.In(loc).Format(time.DateOnly)
						c := days[day]
						c.add(info.Last.counts())
						days[day] = c
					}
				}
				total := info.Total
				prev = &total
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// checkCodex rejects usage that contradicts how the fields relate, which would
// mean Codex changed their meaning.
func checkCodex(u codexUsage) error {
	switch {
	case u.Cached > u.Input:
		return errors.New("codex: cached_input_tokens exceeds input_tokens; the log format may have changed")
	case u.Reasoning > u.Output:
		return errors.New("codex: reasoning_output_tokens exceeds output_tokens; the log format may have changed")
	case u.Total != 0 && u.Total != u.Input+u.Output:
		return errors.New("codex: total_tokens is not input + output; the log format may have changed")
	}
	return nil
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
