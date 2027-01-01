package main

import (
	"encoding/xml"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Tianbo-Qiu/Tianbo-Qiu/collector/activity"
)

func pacific(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// testRepos gives repos a and b 1,500 lines between them, 40 of them added
// today, plus the given commits.
func testRepos(history map[string][]commit) map[string]*repoData {
	repos := map[string]*repoData{
		"a": {
			purposes: breakdown{source: 540, tests: 200, docs: 200, config: 60},
			langs:    map[string]int{"Go": 700, "Markdown": 200, "YAML": 60, "SQL": 40},
			before:   map[string]int{"Go": 660, "Markdown": 200, "YAML": 60, "SQL": 40},
		},
		"b": {
			purposes: breakdown{source: 500},
			langs:    map[string]int{"JavaScript": 500},
			before:   map[string]int{"JavaScript": 500},
		},
	}
	for name, commits := range history {
		repos[name].commits = commits
	}
	return repos
}

func TestBuildReportShowsLastActiveDayWhenTodayIsQuiet(t *testing.T) {
	loc := pacific(t)
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, loc)
	at := func(day, hour int) time.Time { return time.Date(2026, 11, day, hour, 0, 0, 0, loc) }
	history := map[string][]commit{
		"a": {
			{at: at(25, 10), add: 10, del: 2, paths: []string{"main.go", "x.go"}},
			{at: at(25, 23), add: 5, paths: []string{"main.go"}},
			{at: at(20, 12), add: 99, paths: []string{"old.go"}},
		},
		"b": {
			{at: at(25, 11), add: 1, del: 1, paths: []string{"main.go"}}, // same name, other repo
			{at: at(28, 1), add: 1000, paths: []string{"future.go"}},     // after now: ignored
		},
	}
	r := buildReport(testRepos(history), nil, now, loc, "me")

	want := DayStat{Date: "2026-11-25", Add: 16, Del: 3, Commits: 3, Files: 3}
	if r.Shown != want || r.ShownToday {
		t.Errorf("Shown = %+v (today=%v), want %+v", r.Shown, r.ShownToday, want)
	}
	if r.Commits != 4 || r.LOC != 1500 || r.LOCDelta != 40 || r.Repos != 2 {
		t.Errorf("totals: commits %d loc %d delta %d repos %d", r.Commits, r.LOC, r.LOCDelta, r.Repos)
	}
	if len(r.Days) != 30 || r.Days[0].Date != "2026-10-29" || r.Days[29].Date != "2026-11-27" {
		t.Fatalf("Days span %s..%s (%d)", r.Days[0].Date, r.Days[len(r.Days)-1].Date, len(r.Days))
	}
	if d := r.Days[27]; d.Date != "2026-11-25" || d.Add != 16 {
		t.Errorf("Days[27] = %+v", d)
	}
}

func TestBuildReportPrefersTodayOnceItHasCommits(t *testing.T) {
	loc := pacific(t)
	now := time.Date(2026, 11, 27, 16, 0, 0, 0, loc)
	history := map[string][]commit{"a": {
		{at: time.Date(2026, 11, 27, 0, 30, 0, 0, loc), add: 3, paths: []string{"a.go"}},
		{at: time.Date(2026, 11, 26, 12, 0, 0, 0, loc), add: 50, paths: []string{"b.go"}},
	}}
	r := buildReport(testRepos(history), nil, now, loc, "me")
	if !r.ShownToday || r.Shown.Add != 3 || r.Activity != (activity.Counts{}) {
		t.Errorf("Shown = %+v today=%v tokens=%v", r.Shown, r.ShownToday, r.Activity)
	}
}

func TestLangRowsFoldsTail(t *testing.T) {
	rows := langRows(map[string]int{"Go": 700, "JavaScript": 500, "Markdown": 200, "YAML": 60, "SQL": 40})
	if len(rows) != 4 || rows[0].Name != "Go" || rows[3].Name != "Other" || rows[3].Lines != 100 ||
		strings.Join(rows[3].Others, ",") != "YAML,SQL" {
		t.Errorf("rows = %+v", rows)
	}
	// Exactly one language past the top three is shown by name, not as "Other".
	rows = langRows(map[string]int{"Go": 4, "JavaScript": 3, "Markdown": 2, "YAML": 1})
	if rows[3].Name != "YAML" {
		t.Errorf("rows = %+v", rows)
	}
}

func TestRenderIsWellFormedXML(t *testing.T) {
	loc := pacific(t)
	now := time.Date(2027, 1, 1, 16, 5, 0, 0, loc)
	history := map[string][]commit{"a": {{at: now.Add(-time.Hour), add: 346, paths: []string{"a.go"}}}}
	tok := activity.Days{"2027-01-01": {Input: 1, Output: 2, Reasoning: 3, Tools: 4, Turns: 5, ActiveMS: 61000}}
	for _, r := range []*Report{
		buildReport(testRepos(history), tok, now, loc, "me"),
		buildReport(nil, nil, now, loc, "me"), // no data at all
	} {
		svg := render(r)
		dec := xml.NewDecoder(strings.NewReader(svg))
		for {
			_, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("render produced bad XML: %v", err)
			}
		}
	}
}

func TestParseRepoList(t *testing.T) {
	got, err := parseRepoList(" me/a,me/b\nme/c  me/a ME/A\n")
	if err != nil || strings.Join(got, " ") != "me/a me/b me/c" {
		t.Errorf("got %v, %v", got, err)
	}
	for _, bad := range []string{"", " \n", "me", "me/a/b", "/a", "me/"} {
		if _, err := parseRepoList(bad); err == nil {
			t.Errorf("parseRepoList(%q) accepted", bad)
		}
	}
}

func TestActivityPanel(t *testing.T) {
	days := activity.Days{
		"2026-12-31": {Input: 1000000},
		"2027-01-01": {Input: 2300, Reasoning: 300, Output: 1400, Tools: 7, Turns: 2, ActiveMS: 65000},
		"2027-01-02": {Input: 999},
	}
	loc := pacific(t)
	r := buildReport(nil, days, time.Date(2027, 1, 1, 18, 0, 0, 0, loc), loc, "me")
	if r.Activity != days[activity.Start] {
		t.Fatal(r.Activity)
	}
	svg := render(r)
	for _, label := range []string{"SINCE 1 JAN 2027", "Uncached input", "2,300", "Generated tokens", "1,700", "Reasoning", ">300<", "17.6%", "TOOL CALLS", "USER TURNS", "AGENT TIME", "1m 05s"} {
		if !strings.Contains(svg, label) {
			t.Errorf("missing %q", label)
		}
	}
	for _, l := range aiLogos {
		if l.name == "Claude" {
			t.Fatal("removed logo returned")
		}
	}
}

func TestReasoningShare(t *testing.T) {
	for _, tc := range []struct {
		reasoning, output int64
		want              string
	}{
		{0, 0, "—"},
		{0, 12, "0.0%"},
		{12, 0, "100.0%"},
		{1, 9999, "&lt;0.1%"},
		{9999, 1, "&gt;99.9%"},
		{3665, 34817, "9.5%"},
	} {
		panel := renderActivity(activity.Counts{Input: 166405, Reasoning: tc.reasoning, Output: tc.output})
		if !strings.Contains(panel, ">"+tc.want+"<") || strings.Contains(panel, "Other output") {
			t.Errorf("reasoning %d, output %d: expected %s in %s", tc.reasoning, tc.output, tc.want, panel)
		}
	}
}

func TestReasoningShareUsesCombinedTotals(t *testing.T) {
	days := activity.Days{
		"2027-01-01": {Reasoning: 20, Output: 80},
		"2027-01-02": {Reasoning: 5, Output: 15},
	}
	panel := renderActivity(days.Total("2027-01-02"))
	if !strings.Contains(panel, ">20.8%<") || !strings.Contains(panel, `width="75.00" height="7" fill="`+blue+`"`) {
		t.Errorf("expected reasoning to occupy 25 of 120 generated tokens: %s", panel)
	}
}

func TestDailyMixAndSmallLanguages(t *testing.T) {
	loc := pacific(t)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, loc)
	repos := map[string]*repoData{
		"a": {langs: map[string]int{"Go": 1000, "SQL": 1}, commits: []commit{
			{at: now, add: 7, byLang: map[string]int{"Go": 4, "Markdown": 3}},
		}},
		"b": {commits: []commit{{at: now, add: 2, byLang: map[string]int{"Markdown": 2}}}},
	}
	r := buildReport(repos, nil, now, loc, "me")
	svg := render(r)
	if !strings.Contains(svg, "56% OF ADDITIONS IN MARKDOWN") || !strings.Contains(svg, "&lt;0.1%") {
		t.Fatal("daily mix or small language share missing")
	}
	if err := xml.Unmarshal([]byte(svg), new(struct{})); err != nil {
		t.Fatal(err)
	}
}

func TestPurposeShares(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	r := buildReport(testRepos(nil), nil, now, time.UTC, "me")
	if r.Purposes != (breakdown{source: 1040, tests: 200, docs: 200, config: 60}) {
		t.Fatalf("purposes across repos = %v", r.Purposes)
	}
	svg := render(r)
	for _, label := range []string{"SOURCE", "TESTS", "DOCS", "CONFIG &amp; INFRA", ">1,040<", ">69.3%<", ">13.3%<", ">4.0%<"} {
		if !strings.Contains(svg, label) {
			t.Errorf("missing %q", label)
		}
	}
}
