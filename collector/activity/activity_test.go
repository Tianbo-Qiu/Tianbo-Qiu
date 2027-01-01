package activity

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCollect(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "opencode.db")
	// Jan 1 midnight Pacific is 08:00 UTC. One OpenCode assistant overlaps
	// Codex. The second agent and both tools overlap the first assistant.
	const sql = `CREATE TABLE session_v2(id TEXT,parent_id TEXT);
 CREATE TABLE session_message(session_id TEXT,type TEXT,time_updated INTEGER,data TEXT);
 CREATE TABLE session_part(type TEXT,time_updated INTEGER,data TEXT);
 INSERT INTO session_v2 VALUES ('a',NULL),('child','a');
 INSERT INTO session_message VALUES
 ('a','user',1798790401000,'{"time":{"created":1798790401000}}'),
 ('child','user',1798790402000,'{"time":{"created":1798790402000}}'),
 ('a','assistant',1798790415000,'{"model":{"id":"claude"},"time":{"created":1798790405000,"completed":1798790415000},"tokens":{"input":4,"output":1,"reasoning":3,"cache":{"read":300,"write":10}}}'),
 ('child','assistant',1798790414000,'{"model":{"id":"local"},"time":{"created":1798790406000,"completed":1798790414000},"tokens":{"input":5,"output":2}}');
 INSERT INTO session_part VALUES
 ('tool',1798790411000,'{"time":{"ran":1798790409000,"completed":1798790411000}}'),
 ('tool',1798790414000,'{"time":{"ran":1798790410000,"completed":1798790414000}}'),
 ('tool',1798790415000,'{"time":{"created":1798790410000}}');`
	if b, err := exec.Command("sqlite3", "-init", os.DevNull, db, sql).CombinedOutput(); err != nil {
		t.Fatalf("%s %v", b, err)
	}
	const log = `{"timestamp":"2027-01-01T07:59:59Z","type":"token_usage_record","payload":{"response_id":"prev","usage":{"input_tokens":500}}}
{"timestamp":"2027-01-01T08:00:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"one","turn_attribution":{"turn_trigger":"user"}}}
{"timestamp":"2027-01-01T08:00:01Z","type":"response_item","payload":{"type":"custom_tool_call","call_id":"c"}}
{"timestamp":"2027-01-01T08:00:02Z","type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"c"}}
{"timestamp":"2027-01-01T08:00:03Z","type":"token_usage_record","payload":{"response_id":"r","usage":{"input_tokens":100,"cached_input_tokens":70,"output_tokens":16,"reasoning_output_tokens":6}}}
{"timestamp":"2027-01-01T08:00:03Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100}}}}
{"timestamp":"2027-01-01T08:00:10Z","type":"event_msg","payload":{"type":"task_complete","duration_ms":10000}}
`
	guardian := `{"type":"session_meta","payload":{"thread_source":"guardian_review"}}` + "\n" + strings.ReplaceAll(log, "\"r\"", "\"guardian\"")
	for name, data := range map[string]string{"a.jsonl": log, "copy.jsonl": log, "guardian.jsonl": guardian} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		modified := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	days, err := Collect(dir, db, time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	want := Counts{Input: 49, Reasoning: 9, Output: 13, Tools: 3, Turns: 2, ActiveMS: 15000}
	if len(days) != 1 || days[Start] != want {
		t.Fatalf("got %v, want %v", days, want)
	}
}

func TestTimeAcrossMidnight(t *testing.T) {
	loc, _ := time.LoadLocation("America/Los_Angeles")
	midnight := time.Date(2027, 1, 2, 0, 0, 0, 0, loc).UnixMilli()
	c := counter{days: Days{}, loc: loc, start: midnight - 1000, now: midnight + 4000, spans: []span{{midnight + 1000, midnight + 10000}, {midnight - 2000, midnight + 2000}}}
	c.mergeTime()
	if c.days[Start].ActiveMS != 1000 || c.days["2027-01-02"].ActiveMS != 4000 {
		t.Fatal(c.days)
	}
}

func TestBadUsage(t *testing.T) {
	c := counter{days: Days{}, loc: time.UTC, now: 2000000000000}
	err := c.rollout(strings.NewReader(`{"timestamp":"2027-01-01T08:00:01Z","type":"token_usage_record","payload":{"response_id":"r","usage":{"input_tokens":2,"cached_input_tokens":3}}}`), map[string]bool{})
	if err == nil {
		t.Fatal("invalid totals accepted")
	}
}

func TestLiveTurnStopsAtLastRecordedResponse(t *testing.T) {
	c := counter{days: Days{}, loc: time.UTC, now: 2000000000000}
	log := `{"timestamp":"2027-01-01T08:00:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t","turn_attribution":{"turn_trigger":"user"}}}
{"timestamp":"2027-01-01T08:00:04Z","type":"token_usage_record","payload":{"turn_id":"t","response_id":"r","usage":{"input_tokens":20}}}
{"timestamp":`
	if err := c.rollout(strings.NewReader(log), map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	c.mergeTime()
	if c.days[Start].ActiveMS != 4000 {
		t.Fatal(c.days)
	}
}
