package activity

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
)

// Project only timing and usage fields from OpenCode's SQLite database.
// A separate tool query avoids multiplying tokens by the number of calls.
const query = `SELECT m.type AS kind,
 json_extract(m.data,'$.time.created') AS start,
 json_extract(m.data,'$.time.completed') AS end,
 json_extract(m.data,'$.tokens.input') AS input,
 json_extract(m.data,'$.tokens.cache.write') AS writes,
 json_extract(m.data,'$.tokens.reasoning') AS reasoning,
 json_extract(m.data,'$.tokens.output') AS output
 FROM session_message m JOIN session_v2 s ON s.id=m.session_id
 WHERE (m.type='assistant' OR (m.type='user' AND s.parent_id IS NULL))
 AND m.time_updated >= %d
 UNION ALL
 SELECT 'tool', json_extract(data,'$.time.ran'), json_extract(data,'$.time.completed'),
 0,0,0,0 FROM session_part WHERE type='tool' AND time_updated >= %d`

func (c *counter) openCode(path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	cmd := exec.Command("sqlite3", "-batch", "-init", os.DevNull, "-readonly", "-json", "-cmd", ".timeout 3000", path, fmt.Sprintf(query, c.start, c.start))
	out, err := cmd.Output()
	if err != nil {
		var ex *exec.ExitError
		if errors.As(err, &ex) {
			return fmt.Errorf("usage query failed: %s", ex.Stderr)
		}
		return err
	}
	if len(out) == 0 {
		return nil
	}
	var rows []struct {
		Kind                                         string
		Start, End, Input, Writes, Reasoning, Output int64
	}
	if err := json.Unmarshal(out, &rows); err != nil {
		return err
	}
	for _, r := range rows {
		if r.Start <= 0 {
			continue
		}
		switch r.Kind {
		case "user":
			c.add(r.Start, Counts{Turns: 1})
		case "tool":
			c.add(r.Start, Counts{Tools: 1})
		case "assistant":
			if r.Input < 0 || r.Writes < 0 || r.Output < 0 || r.Reasoning < 0 {
				return errors.New("negative usage")
			}
			// OpenCode stores cache writes and reasoning separately.
			c.add(r.Start, Counts{Input: r.Input + r.Writes, Reasoning: r.Reasoning, Output: r.Output})
		}
		if r.End > r.Start {
			c.spans = append(c.spans, span{r.Start, r.End})
		}
	}
	return nil
}
