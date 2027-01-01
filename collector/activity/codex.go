package activity

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type usage struct {
	Input     int64 `json:"input_tokens"`
	Cached    int64 `json:"cached_input_tokens"`
	Output    int64 `json:"output_tokens"`
	Reasoning int64 `json:"reasoning_output_tokens"`
}

type event struct {
	Timestamp time.Time
	Type      string
	Payload   struct {
		Type, Model string
		Source      string `json:"thread_source"`
		Trigger     struct {
			Kind string `json:"turn_trigger"`
		} `json:"turn_attribution"`
		Root     string `json:"root_turn_id"`
		Turn     string `json:"turn_id"`
		Response string `json:"response_id"`
		Call     string `json:"call_id"`
		Duration int64  `json:"duration_ms"`
		Usage    *usage
	}
}

func (c *counter) codex(root string) error {
	seen := map[string]bool{}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		// A session begun in December can continue in January.
		if info.ModTime().UnixMilli() < c.start {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		if err := c.rollout(f, seen); err != nil {
			return fmt.Errorf("%s: %w", d.Name(), err)
		}
		return nil
	})
}

func (c *counter) rollout(f io.Reader, seen map[string]bool) error {
	br := bufio.NewReader(f)
	haveUsage, hasLegacy := false, false
	// A live turn contributes only through the last recorded response.
	// A completed turn uses Codex's reported duration instead.
	pending := map[string]span{}
	for n := 1; ; n++ {
		line, err := br.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return err
		}
		if len(bytes.TrimSpace(line)) == 0 {
			if err == io.EOF {
				break
			}
			continue
		}
		var e event
		if decodeErr := json.Unmarshal(line, &e); decodeErr != nil {
			if err == io.EOF {
				break
			} // an unfinished write in a live log
			return fmt.Errorf("invalid event on line %d", n)
		}
		p := e.Payload
		if e.Type == "session_meta" && p.Source == "guardian_review" {
			return nil
		}
		at := e.Timestamp.UnixMilli()
		if at > c.now {
			continue
		}
		if e.Type == "event_msg" && p.Type == "task_started" && p.Turn != "" {
			pending[p.Turn] = span{start: at}
		}
		if at < c.start {
			continue
		}
		var id string
		var counts Counts
		switch {
		case e.Type == "token_usage_record":
			haveUsage = true
			if p.Model == "codex-auto-review" {
				continue
			}
			if s, ok := pending[p.Turn]; ok {
				s.end = at
				pending[p.Turn] = s
			}
			u := p.Usage
			if u == nil || u.Cached < 0 || u.Cached > u.Input || u.Reasoning < 0 || u.Reasoning > u.Output {
				return fmt.Errorf("invalid usage on line %d", n)
			}
			id = p.Response
			counts = Counts{Input: u.Input - u.Cached, Reasoning: u.Reasoning, Output: u.Output - u.Reasoning}
		case e.Type == "event_msg" && p.Type == "token_count":
			// These repeat the per-response records, sometimes several times.
			hasLegacy = hasLegacy || bytes.Contains(line, []byte(`"last_token_usage"`))
			continue
		case e.Type == "response_item" && (p.Type == "function_call" || p.Type == "custom_tool_call"):
			id = p.Call
			counts.Tools = 1
		case e.Type == "event_msg" && p.Type == "task_started":
			if p.Trigger.Kind != "user" || (p.Root != "" && p.Root != p.Turn) {
				continue
			}
			id = p.Turn
			counts.Turns = 1
		case e.Type == "event_msg" && p.Type == "task_complete":
			if p.Duration > 0 {
				c.spans = append(c.spans, span{at - p.Duration, at})
				delete(pending, p.Turn)
			}
			continue
		default:
			continue
		}
		if id == "" {
			return fmt.Errorf("missing event identifier on line %d", n)
		}
		key := e.Type + ":" + id
		if !seen[key] {
			c.add(at, counts)
			seen[key] = true
		}
	}
	if hasLegacy && !haveUsage {
		return errors.New("found token_count events without per-response usage records")
	}
	for _, s := range pending {
		if s.end > s.start {
			c.spans = append(c.spans, s)
		}
	}
	return nil
}
