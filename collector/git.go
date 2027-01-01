package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type commit struct {
	at       time.Time      // author date
	add, del int            // counted lines only (see excluded/identify)
	byLang   map[string]int // additions by file type
	paths    []string       // counted files the commit touched
}

// tokenEnv names the variable holding a GitHub token for private repos.
const tokenEnv = "CODE_STATS_TOKEN"

// cloneRepo clones github.com/<repo>. When CODE_STATS_TOKEN is set the token
// is sent as an auth header through git's environment config, so it never
// appears in the command line or in error messages. If GitHub rejects the
// token (expired, revoked), the clone is retried without it, so public repos
// keep being counted and only private ones fail.
func cloneRepo(workDir, repo string) (string, error) {
	dir := filepath.Join(workDir, strings.ReplaceAll(repo, "/", "__"))
	url := "https://github.com/" + repo + ".git"
	noPrompt := []string{"GIT_TERMINAL_PROMPT=0"} // fail instead of asking for a password

	tok := os.Getenv(tokenEnv)
	if tok == "" {
		_, err := runGitEnv("", noPrompt, "clone", "--quiet", url, dir)
		return dir, err
	}
	auth := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + tok))
	withToken := append(noPrompt,
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http.https://github.com/.extraheader",
		"GIT_CONFIG_VALUE_0=AUTHORIZATION: basic "+auth,
	)
	_, tokErr := runGitEnv("", withToken, "clone", "--quiet", url, dir)
	if tokErr == nil {
		return dir, nil
	}
	os.RemoveAll(dir)
	if _, err := runGitEnv("", noPrompt, "clone", "--quiet", url, dir); err != nil {
		return "", tokErr
	}
	log.Printf("warning: %s was rejected; cloned without it (public repo)", tokenEnv)
	return dir, nil
}

// readCommits uses the same first-parent snapshot as the line count. Once
// reachable, non-merge commits (including merged branches) use author dates.
func readCommits(dir, rev string) ([]commit, error) {
	if rev == "" {
		return nil, nil
	}
	// With -z, names are literal, even when they include tabs, arrows or
	// newlines. Raw entries provide the modes and blob IDs missing in numstat.
	out, err := runGit(dir, "log", "--no-merges", "--no-ext-diff", "--no-textconv",
		"--find-renames", "--raw", "--no-abbrev", "--numstat", "-z", "--format=@%at%x09%an", rev, "--")
	if err != nil {
		return nil, err
	}

	type edit struct {
		index, add, del int
		name, lang, oid string
	}
	var commits []commit
	var edits []edit
	var objects []string
	inspect := map[string]bool{}
	// Git writes the raw section before the stats for each commit.
	type file struct{ mode, oid string }
	files := map[string]file{}
	idx := -1
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		record := strings.TrimPrefix(fields[i], "\n")
		if record == "" {
			continue
		}
		if header, ok := strings.CutPrefix(record, "@"); ok {
			clear(files)
			idx = -1
			at, author, ok := strings.Cut(header, "\t")
			sec, err := strconv.ParseInt(at, 10, 64)
			if !ok || err != nil {
				return nil, fmt.Errorf("invalid Git commit header")
			}
			if strings.HasSuffix(author, "[bot]") {
				continue
			}
			idx = len(commits)
			commits = append(commits, commit{at: time.Unix(sec, 0)})
			continue
		}
		if record[0] == ':' {
			meta := strings.Fields(record[1:])
			if len(meta) != 5 {
				return nil, fmt.Errorf("invalid Git raw entry")
			}
			i++
			if strings.HasPrefix(meta[4], "R") {
				i++
			}
			if i >= len(fields) {
				return nil, fmt.Errorf("missing Git path")
			}
			f := file{meta[1], meta[3]}
			if meta[4] == "D" {
				f = file{meta[0], meta[2]}
			}
			files[fields[i]] = f
			continue
		}
		parts := strings.SplitN(record, "\t", 3)
		if len(parts) != 3 {
			return nil, fmt.Errorf("invalid Git numstat entry")
		}
		name := parts[2]
		if name == "" {
			// Rename: the following two records hold the old and new names.
			i += 2
			if i >= len(fields) {
				return nil, fmt.Errorf("truncated Git rename")
			}
			name = fields[i]
		}
		if idx < 0 || parts[0] == "-" {
			continue
		}
		f, ok := files[name]
		if !ok {
			return nil, fmt.Errorf("missing Git mode for a changed path")
		}
		lang := identify(name).name
		if !regular(f.mode) || excluded(name) || lang == "" {
			continue
		}
		add, aErr := strconv.Atoi(parts[0])
		del, dErr := strconv.Atoi(parts[1])
		if aErr != nil || dErr != nil {
			return nil, fmt.Errorf("invalid Git line counts")
		}
		if lang == "Go" && !inspect[f.oid] {
			inspect[f.oid] = true
			objects = append(objects, f.oid)
		}
		edits = append(edits, edit{idx, add, del, name, lang, f.oid})
	}
	generated := map[string]bool{}
	err = readBlobs(dir, objects, func(i int, data []byte) {
		if generatedGo(data) {
			generated[objects[i]] = true
		}
	})
	if err != nil {
		return nil, err
	}
	for _, e := range edits {
		if e.lang == "Go" && generated[e.oid] {
			continue
		}
		c := &commits[e.index]
		c.add += e.add
		c.del += e.del
		c.paths = append(c.paths, e.name)
		if c.byLang == nil {
			c.byLang = make(map[string]int)
		}
		c.byLang[e.lang] += e.add
	}
	return commits, nil
}

func regular(mode string) bool { return mode == "100644" || mode == "100755" }

// revAt returns the default branch's commit as of t (the last commit on its
// first-parent line committed at or before t), or "" if there was none yet.
func revAt(dir string, t time.Time) (string, error) {
	out, err := runGit(dir, "rev-list", "-1", "--first-parent", "--before="+t.Format(time.RFC3339), "HEAD")
	return strings.TrimSpace(out), err
}

type treeCounts struct {
	langs    map[string]int
	purposes breakdown
}

// countLines counts non-blank lines by type and purpose in the files tracked at rev,
// read from git's object store so any past commit can be counted. An empty
// rev counts nothing.
func countLines(dir, rev string) (treeCounts, error) {
	counts := treeCounts{langs: map[string]int{}}
	if rev == "" {
		return counts, nil
	}
	out, err := runGit(dir, "ls-tree", "-r", "-z", rev)
	if err != nil {
		return counts, err
	}

	// Each entry is "<mode> <type> <object>\t<path>". Only regular files count:
	// symlinks (120000) and submodules (160000) are skipped.
	var objects []string
	type file struct {
		lang    string
		purpose purpose
	}
	var files []file
	for _, entry := range strings.Split(out, "\x00") {
		meta, path, ok := strings.Cut(entry, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 3 || !regular(f[0]) || excluded(path) {
			continue
		}
		if ft := identify(path); ft.name != "" {
			objects = append(objects, f[2])
			files = append(files, file{ft.name, ft.purpose(path)})
		}
	}
	err = readBlobs(dir, objects, func(i int, data []byte) {
		f := files[i]
		if bytes.IndexByte(data, 0) >= 0 || (f.lang == "Go" && generatedGo(data)) {
			return
		}
		for line := range bytes.SplitSeq(data, []byte("\n")) {
			if len(bytes.TrimSpace(line)) > 0 {
				counts.langs[f.lang]++
				counts.purposes[f.purpose]++
			}
		}
	})
	return counts, err
}

// readBlobs reads blobs in order, using one Git process for the batch.
func readBlobs(dir string, objects []string, visit func(int, []byte)) error {
	if len(objects) == 0 {
		return nil
	}
	cmd := exec.Command("git", "cat-file", "--batch")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(strings.Join(objects, "\n") + "\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// Reap the subprocess even on a truncated or malformed batch.
	defer func() {
		if cmd.ProcessState == nil {
			stdout.Close()
			cmd.Wait()
		}
	}()
	r := bufio.NewReader(stdout)
	for i := range objects {
		// "<object> blob <size>\n<content>\n"
		header, err := r.ReadString('\n')
		if err != nil {
			return fmt.Errorf("git cat-file: %w", err)
		}
		f := strings.Fields(header)
		if len(f) != 3 || f[1] != "blob" {
			return fmt.Errorf("git cat-file: unexpected header %q", header)
		}
		size, err := strconv.Atoi(f[2])
		if err != nil {
			return fmt.Errorf("git cat-file: bad size in %q", header)
		}
		data := make([]byte, size+1) // content plus the trailing newline
		if _, err := io.ReadFull(r, data); err != nil {
			return fmt.Errorf("git cat-file: %w", err)
		}
		visit(i, data[:size])
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("git cat-file: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func runGit(dir string, args ...string) (string, error) {
	return runGitEnv(dir, nil, args...)
}

// runGitEnv runs git with extra environment variables on top of ours.
func runGitEnv(dir string, env []string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}
