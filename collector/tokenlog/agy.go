package tokenlog

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// agy (Antigravity CLI) reports each model response through OpenTelemetry as
// a log event named "antigravity.gen_ai.usage". The agy-otel-sink command
// receives those events and appends one AgyCall per line to a JSONL file,
// which ScanAgy reads. That export is agy's own, with named attributes, so it
// is the source of record from the day it is switched on.
//
// Calls from before then exist only in agy's conversation databases; see
// ReadAgyDB for the one-time import.

// AgyCall is one model response's usage, as the sink records it.
type AgyCall struct {
	Time       time.Time `json:"time"`
	ResponseID string    `json:"response_id"`
	Model      string    `json:"model,omitempty"`
	// Usage holds every gen_ai.usage.* and antigravity.usage.* attribute of
	// the event, named as agy sends them, so nothing is lost if the mapping
	// below needs to change.
	Usage map[string]int64 `json:"usage"`
}

// Attribute names in AgyCall.Usage.
const (
	agyInput      = "gen_ai.usage.input_tokens"
	agyOutput     = "gen_ai.usage.output_tokens" // thinking included
	agyCacheRead  = "gen_ai.usage.cache_read.input_tokens"
	agyCacheWrite = "gen_ai.usage.cache_creation.input_tokens"
	agyThinking   = "antigravity.usage.thinking_output_tokens"
)

// AgyInputIncludesCache says whether agy's input_tokens already counts the
// cache_read tokens (as OpenAI's does). agy's database keeps them apart; the
// export is unconfirmed until `report-tokens -agy-check` compares the two on a
// call with cache reads.
var AgyInputIncludesCache = false

func (c AgyCall) counts() Counts {
	u := c.Usage
	in := u[agyInput]
	if AgyInputIncludesCache {
		in -= u[agyCacheRead]
	}
	return Counts{Input: in, Output: u[agyOutput], CacheWrite: u[agyCacheWrite], CacheRead: u[agyCacheRead]}
}

// check rejects a call whose numbers contradict each other.
func (c AgyCall) check() error {
	u := c.Usage
	switch {
	case c.ResponseID == "":
		return errors.New("agy: usage record without a response ID")
	case c.Time.IsZero():
		return fmt.Errorf("agy: response %s has no time", c.ResponseID)
	case u[agyThinking] > u[agyOutput]:
		return fmt.Errorf("agy: response %s has more thinking than output tokens; the format may have changed", c.ResponseID)
	case AgyInputIncludesCache && u[agyCacheRead] > u[agyInput]:
		return fmt.Errorf("agy: response %s has more cache-read than input tokens", c.ResponseID)
	}
	return nil
}

// ReadAgyCalls reads the sink's JSONL file. A missing file returns no calls.
func ReadAgyCalls(path string) ([]AgyCall, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var calls []AgyCall
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for n := 1; sc.Scan(); n++ {
		var c AgyCall
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, n, err)
		}
		calls = append(calls, c)
	}
	return calls, sc.Err()
}

// AgyDays totals calls per day in loc, each response ID once. Only days
// before `before` (YYYY-MM-DD) are kept, unless before is "".
func AgyDays(calls []AgyCall, loc *time.Location, before string) (map[string]Counts, error) {
	days := map[string]Counts{}
	seen := map[string]bool{}
	for _, c := range calls {
		if err := c.check(); err != nil {
			return nil, err
		}
		if seen[c.ResponseID] {
			continue // the exporter retried, or the call is in both sources
		}
		seen[c.ResponseID] = true
		day := c.Time.In(loc).Format(time.DateOnly)
		if before != "" && day >= before {
			continue
		}
		sum := days[day]
		sum.add(c.counts())
		days[day] = sum
	}
	return days, nil
}
