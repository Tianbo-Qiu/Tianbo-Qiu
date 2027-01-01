// Package activity aggregates local agent records without exporting prompts,
// identifiers, model names or file paths.
package activity

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"
)

const Start = "2027-01-01"

type Counts struct {
	Input     int64 `json:"fresh_input"`
	Reasoning int64 `json:"reasoning"`
	Output    int64 `json:"other_output"`
	Tools     int64 `json:"tool_calls"`
	Turns     int64 `json:"user_turns"`
	ActiveMS  int64 `json:"active_ms"`
}

type Days map[string]Counts

// Generated includes the separately recorded reasoning tokens exactly once.
func (c Counts) Generated() int64 { return c.Reasoning + c.Output }

func (d Days) Total(through string) Counts {
	var t Counts
	for day, n := range d {
		if day >= Start && day <= through {
			t.add(n)
		}
	}
	return t
}

func Load(path string) (Days, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Days{}, nil
	}
	if err != nil {
		return nil, err
	}
	var d Days
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, err
	}
	for day, c := range d {
		if _, err := time.Parse(time.DateOnly, day); err != nil || day < Start || c.Input < 0 || c.Reasoning < 0 || c.Output < 0 || c.Tools < 0 || c.Turns < 0 || c.ActiveMS < 0 {
			return nil, fmt.Errorf("invalid activity on %q", day)
		}
	}
	return d, nil
}

type span struct{ start, end int64 }
type counter struct {
	loc        *time.Location
	start, now int64
	days       Days
	spans      []span
}

func Collect(codex, opencode string, now time.Time) (Days, error) {
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		return nil, err
	}
	start, err := time.ParseInLocation(time.DateOnly, Start, loc)
	if err != nil {
		return nil, err
	}
	c := counter{loc: loc, start: start.UnixMilli(), now: now.UnixMilli(), days: Days{}}
	if err := c.codex(codex); err != nil {
		return nil, fmt.Errorf("codex: %w", err)
	}
	if err := c.openCode(opencode); err != nil {
		return nil, fmt.Errorf("opencode: %w", err)
	}
	c.mergeTime()
	return c.days, nil
}

func (c *counter) add(at int64, n Counts) {
	if at < c.start || at > c.now || n == (Counts{}) {
		return
	}
	day := time.UnixMilli(at).In(c.loc).Format(time.DateOnly)
	t := c.days[day]
	t.add(n)
	c.days[day] = t
}

func (t *Counts) add(n Counts) {
	t.Input += n.Input
	t.Reasoning += n.Reasoning
	t.Output += n.Output
	t.Tools += n.Tools
	t.Turns += n.Turns
	t.ActiveMS += n.ActiveMS
}

// Charge elapsed wall time once even when several sessions overlap. Split
// at local midnight, including on 23- and 25-hour days.
func (c *counter) mergeTime() {
	slices.SortFunc(c.spans, func(a, b span) int { return cmp.Compare(a.start, b.start) })
	cursor := c.start
	for _, s := range c.spans {
		start, end := max(cursor, s.start), min(s.end, c.now)
		for start < end {
			t := time.UnixMilli(start).In(c.loc)
			next := time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, c.loc).UnixMilli()
			stop := min(next, end)
			c.add(start, Counts{ActiveMS: stop - start})
			start = stop
		}
		cursor = max(cursor, end)
	}
}
