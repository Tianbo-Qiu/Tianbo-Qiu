// Command report-tokens totals AI coding-agent token usage per day (Claude
// Code, Codex and agy) from this machine's logs and records it in
// stats/tokens.json on GitHub, where the profile widget picks it up. It talks to GitHub through the gh CLI, so it
// needs no checkout of the profile repo, only `gh auth login`.
//
// Only daily totals by token type leave the machine: no project names, paths
// or prompts. Run it daily; see README.md for the launchd job.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/Tianbo-Qiu/Tianbo-Qiu/collector/tokenlog"
)

func main() {
	home, _ := os.UserHomeDir()
	projects := flag.String("projects", filepath.Join(home, ".claude", "projects"), "Claude Code session logs")
	codexDir := flag.String("codex", filepath.Join(home, ".codex", "sessions"), "Codex session logs")
	agyLog := flag.String("agy-usage", filepath.Join(home, ".local", "state", "agy-usage", "usage.jsonl"), "agy usage recorded by agy-otel-sink")
	agyDB := flag.String("agy-db", filepath.Join(home, ".gemini", "antigravity-cli", "conversations"), "agy conversation databases (read only with -agy-backfill or -agy-check)")
	agyBackfill := flag.Bool("agy-backfill", false, "also import agy days before today from its conversation databases; run once")
	agyCheck := flag.Bool("agy-check", false, "compare agy calls found in both the usage log and the databases, then exit")
	repo := flag.String("repo", "Tianbo-Qiu/Tianbo-Qiu", "profile repo (owner/name)")
	path := flag.String("path", "stats/tokens.json", "file in the repo")
	tzName := flag.String("tz", "America/Los_Angeles", "timezone that defines a day; must match the collector's")
	dryRun := flag.Bool("dry-run", false, "print the merged file instead of uploading it")
	flag.Parse()

	loc, err := time.LoadLocation(*tzName)
	if err != nil {
		log.Fatal(err)
	}
	if *agyCheck {
		if err := checkAgy(*agyLog, *agyDB); err != nil {
			log.Fatal(err)
		}
		return
	}

	// Scan everything before fetching, so a broken source stops the run
	// before anything is uploaded.
	claude, err := tokenlog.Scan(*projects, loc)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("claude: %d days", len(claude))
	codex, err := tokenlog.ScanCodex(*codexDir, loc)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("codex: %d days", len(codex))
	agyCalls, err := tokenlog.ReadAgyCalls(*agyLog)
	if err != nil {
		log.Fatal(err)
	}
	agy, err := tokenlog.AgyDays(agyCalls, loc, "")
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("agy: %d days from %d recorded calls", len(agy), len(agyCalls))
	var agyPast map[string]tokenlog.Counts
	if *agyBackfill {
		// Finished days only: today is still being recorded by the sink, and
		// a full-day count from the import would hold it above what the sink
		// adds later.
		rows, err := tokenlog.ReadAgyDB(*agyDB)
		if err != nil {
			log.Fatal(err)
		}
		all := agyCalls
		for _, r := range rows {
			all = append(all, r.Call())
		}
		today := time.Now().In(loc).Format(time.DateOnly)
		if agyPast, err = tokenlog.AgyDays(all, loc, today); err != nil {
			log.Fatal(err)
		}
		log.Printf("agy backfill: %d days from %d database calls", len(agyPast), len(rows))
	}

	f, sha, err := fetch(*repo, *path)
	if err != nil {
		log.Fatal(err)
	}
	changed := f.Merge(tokenlog.Claude, claude)
	changed = f.Merge(tokenlog.Codex, codex) || changed
	changed = f.Merge(tokenlog.Agy, agyPast) || changed
	changed = f.Merge(tokenlog.Agy, agy) || changed
	if !changed && sha != "" {
		log.Print("tokens.json is up to date")
		return
	}
	f.UpdatedAt = time.Now().In(loc).Truncate(time.Second)
	data, err := f.Marshal()
	if err != nil {
		log.Fatal(err)
	}
	if *dryRun {
		os.Stdout.Write(data)
		return
	}
	if err := upload(*repo, *path, sha, data); err != nil {
		log.Fatal(err)
	}
	log.Printf("updated %s in %s (%d days)", *path, *repo, len(f.Days))
}

// fetch returns the current file and its blob sha, or an empty file and ""
// if it doesn't exist yet.
func fetch(repo, path string) (*tokenlog.File, string, error) {
	out, err := gh(nil, "api", fmt.Sprintf("repos/%s/contents/%s", repo, path))
	if err != nil {
		if strings.Contains(err.Error(), "HTTP 404") {
			return &tokenlog.File{Days: map[string]tokenlog.Counts{}, Tools: map[string]map[string]tokenlog.Counts{}}, "", nil
		}
		return nil, "", err
	}
	var resp struct {
		SHA     string `json:"sha"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, "", err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(resp.Content, "\n", ""))
	if err != nil {
		return nil, "", err
	}
	f, err := tokenlog.Parse(raw)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", path, err)
	}
	return f, resp.SHA, nil
}

// upload writes the file with one commit. The sha makes GitHub reject the
// write if the file changed since fetch; the next run then merges again.
func upload(repo, path, sha string, data []byte) error {
	body := map[string]string{
		"message": "chore: update token stats",
		"content": base64.StdEncoding.EncodeToString(data),
	}
	if sha != "" {
		body["sha"] = sha
	}
	in, err := json.Marshal(body)
	if err != nil {
		return err
	}
	_, err = gh(in, "api", "-X", "PUT", fmt.Sprintf("repos/%s/contents/%s", repo, path), "--input", "-")
	return err
}

func gh(stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.Command("gh", args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, fmt.Errorf("gh %s: %s", args[1], strings.TrimSpace(stderr.String()))
		}
		return nil, err
	}
	return out, nil
}

// checkAgy compares calls that appear in both of agy's sources, to confirm
// how the export's numbers relate to the database's. It uploads nothing.
func checkAgy(usageLog, dbDir string) error {
	calls, err := tokenlog.ReadAgyCalls(usageLog)
	if err != nil {
		return err
	}
	rows, err := tokenlog.ReadAgyDB(dbDir)
	if err != nil {
		return err
	}
	db := map[string]tokenlog.AgyDBCall{}
	for _, r := range rows {
		db[r.ResponseID] = r
	}
	var both, same, inclusive, cached int
	seen := map[string]bool{}
	for _, c := range calls {
		r, ok := db[c.ResponseID]
		if !ok || seen[c.ResponseID] {
			continue
		}
		seen[c.ResponseID] = true
		both++
		in := c.Usage["gen_ai.usage.input_tokens"]
		out := c.Usage["gen_ai.usage.output_tokens"]
		cr := c.Usage["gen_ai.usage.cache_read.input_tokens"]
		if r.CacheRead > 0 {
			cached++
		}
		switch {
		case out != r.Output || cr != r.CacheRead:
			fmt.Printf("%s: export in=%d out=%d cache_read=%d, database in=%d out=%d cache_read=%d\n",
				c.ResponseID, in, out, cr, r.Input, r.Output, r.CacheRead)
		case in == r.Input:
			same++
		case in == r.Input+r.CacheRead:
			inclusive++
		default:
			fmt.Printf("%s: export input %d matches neither %d nor %d\n", c.ResponseID, in, r.Input, r.Input+r.CacheRead)
		}
	}
	fmt.Printf("%d calls in both sources (%d with cache reads): %d export input = uncached, %d export input includes cache\n",
		both, cached, same, inclusive)
	if cached == 0 {
		fmt.Println("no call with cache reads yet: the input question is still open")
	}
	return nil
}
