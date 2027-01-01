# How the profile widget works

The profile README embeds `assets/code-report.svg`. GitHub Actions computes the code statistics from Git and reads the last published agent snapshot from `stats/activity.json`. The runner has no access to the laptop's session logs.

## Refresh agent activity locally

Run this from the repository root with Go and the SQLite CLI installed.

```sh
cd collector
go run . -refresh-activity
```

This reads Codex rollouts in `~/.codex/sessions` and all models in the OpenCode database at `~/.local/share/opencode/opencode.db`. It updates just the local daily snapshot and the activity panel in the existing SVG. The timestamp in the masthead belongs to the code snapshot. Refreshing activity does not clone repos, contact GitHub, upload files, or start a service. The snapshot contains calendar dates and six numbers per day. It leaves out prompts, tool arguments, paths, model names and identifiers.

The series starts at midnight Pacific on January 1, 2027. The start date is fixed. `stats/tokens.json` and the old `report-tokens` and `agy-otel-sink` commands belong to the previous series. Neither command is required.

| Figure | What counts |
|---|---|
| Uncached input | Input tokens processed without a cache hit. This includes cache writes and excludes cache reads. Codex reports total input, so we subtract cached input. For OpenCode we add input and cache writes. |
| Generated tokens | All reported output, including reasoning, replies, code and tool requests. Codex includes reasoning in output. OpenCode stores it separately, so the counter adds it once. |
| Reasoning | The count and percentage of generated tokens reported as reasoning. Providers that omit this breakdown can make the percentage look lower. |
| Tool calls | Codex function and custom tool requests, counted once per call ID. OpenCode tool parts that ran, including failures. A shell script is one call regardless of how many commands it runs. |
| User turns | User-triggered root tasks in Codex and user messages in top-level OpenCode sessions. Child agents can add work without adding user turns. |
| Agent time | Elapsed time across Codex tasks and completed OpenCode assistant and tool intervals. Concurrent intervals count once. The counter splits them at Pacific midnight and stores milliseconds. Time spent awaiting an approval inside a task can be included. |

The counter uses Codex per-response usage records and ignores duplicate token summaries and automatic guardian reviews. An unfinished Codex turn contributes through its latest recorded response. The next refresh picks up later events. OpenCode uses recorded start times to assign counts to days. A missing source or a partial rescan that would lower a previously saved day stops the update. Days that have disappeared entirely from local logs retain their saved counts.

## What the card shows

- **Today** shows additions, deletions, commit count and distinct file paths. The note below identifies the file type with the most additions across the selected repos. Before today's first commit, the report switches to the last active date.
- **Tracked lines** shows nonblank lines at the current default-branch snapshots, the change since midnight, repo count and all-time commit count.
- **Last 30 days** covers today and the preceding 29 Pacific dates. Black shows additions and red shows deletions. Each stack scales to the busiest day, with a two-pixel minimum for days with edits. Pale ticks mark zero edits.
- **Source, tests, docs and config & infra** split tracked lines by file purpose. Each file belongs to one category. These percentages and the file type percentages use the same total. Rounding can affect the sum.
- **File types** shows each type’s share of tracked lines. When there are more than four, the table groups all but the largest three under Other.
- **Agent activity** totals the six figures through the report date. The whole bar represents generated tokens. Blue shows reported reasoning and black shows the remaining output. The percentage divides total reasoning by total generated tokens across all days. A dash means there were no generated tokens.

The daily snapshot keeps `reasoning` and `other_output` separate so the renderer can calculate generated tokens without counting reasoning twice. The same data supports tool calls per turn, agent time per turn and uncached input per generated token. Calculate each ratio from the summed counts for the period.

## What counts

The reporting day begins at midnight in `America/Los_Angeles`. Git history measures editing activity. The file tree measures the size of the projects. Both include tests, comments, documentation and configuration.

- **Commits** count non-merge commits reachable from each default-branch snapshot, except authors whose names end in `[bot]`. This includes collaborators and commits with no counted line changes. Each commit contributes to its author date. Work from an unmerged branch is absent until it reaches the default branch.
- **Edits** use Git’s per-commit additions and deletions, including blank lines. Editing the same line twice can count twice. A path touched repeatedly in the same repo on the same day counts as one file. Detected renames use the destination path. Git reports the old path for deletions.
- **Tracked lines** count nonblank lines in the selected snapshots. This includes changes from bots and merge resolutions that are present in the tree. The daily delta compares the latest first-parent commit at or before report time with the last one strictly before midnight. Git records commit times, so the collector cannot recover the exact push time.
- **Scope** follows `collector/lang.go`. Only recognized regular text files count. The collector skips symlinks, submodules, listed lockfiles, vendored folders and generated suffixes. Go files with a standard generated-code header before the package clause are excluded even when their names look handwritten. Generated files without a recognized marker or filename may remain.

### File types and purposes

The Go collector uses a local lookup generated from [GitHub Linguist’s language definitions](https://github.com/github-linguist/linguist/blob/main/lib/linguist/languages.yml). Exact filenames such as `go.mod` take priority. The collector also recognizes common extensionless documents such as `README`. It then tries suffixes from longest to shortest, so `.blade.php` wins over `.php`. Each suffix uses its original case first and lowercase as a fallback. Unknown files are skipped.

For shared extensions, `collector/linguist/generate.rb` specifies a few preferences such as Rust for `.rs` and Markdown for `.md`. Otherwise the primary extension wins, with alphabetical order breaking ties. Linguist groups are combined, so TSX contributes to TypeScript. The lookup uses filenames and extensions for both Git history and line totals. It omits content heuristics, shebang detection and `.gitattributes` language overrides. GitHub’s language bar measures bytes and has different inclusion rules.

The first matching purpose in `collector/lang.go` wins.

1. **Tests** include test and fixture directories such as `tests/`, `__tests__/` and `testdata/`, plus names such as `main_test.go`, `test_api.py` and `page.spec.ts`.
2. **Docs** include prose, MDX and files under documentation directories, including examples and assets.
3. **Config & infra** include CI and deployment directories, build files, Terraform and data formats such as JSON and YAML. Data files outside test and documentation trees can include application data.
4. **Source** includes the remaining programming and markup files, plus SQL, Protocol Buffer, GraphQL and SVG files outside the directories above.

These are whole-file estimates. Tests inside a source file stay with that file. A Python script under `.github/scripts/` counts toward Python by file type and config by purpose.

### Updating language definitions

The collector builds offline with Go. Only regeneration needs Ruby, with its standard YAML and JSON libraries. The first lines of `collector/languages_gen.go` identify the upstream revision. To reproduce the table from the repo root, run

```sh
cd collector
revision=$(sed -n '2s|.*/blob/\([0-9a-f]*\)/.*|\1|p' languages_gen.go)
file=$(mktemp)
curl -fsSL "https://raw.githubusercontent.com/github-linguist/linguist/$revision/lib/linguist/languages.yml" -o "$file"
ruby linguist/generate.rb "$revision" "$file"
go test ./...
go vet ./...
```

The [monthly workflow](../.github/workflows/linguist.yml) checks upstream on the first of each month and also supports manual runs. It regenerates the table, refreshes the license, runs tests and vet, and proposes a pull request when the lookup or license changes. It skips revision-only changes and waits for any previous proposal to be reviewed. Creating a pull request requires the repository to allow GitHub Actions to create pull requests. The workflow uses no private repo list or session data.

## Schedule

The workflow runs every 4 hours (minute 17 UTC), plus at 23:53 Pacific so each day's final numbers are captured. There are two cron lines because GitHub cron is UTC and Pacific shifts with daylight saving. GitHub may start scheduled runs a few minutes late. It also runs whenever `stats/activity.json` changes on `main`.

The bot commits to `main` on every run. **Pull before you push** to this repo.

## Which repos are counted

The list lives in the Actions **secret** `CODE_STATS_REPOS`, not in a file, so this public repo never names the repos it counts. It's a secret rather than a variable because Actions prints a step's variables at the top of its public log, while secrets show as `***`. Entries are `owner/name`, separated by commas, spaces or newlines. The collector logs repos by number ("repo 2 of 3") and tells Actions to mask every name, so they don't appear in the run logs either, even in a clone error.

Every repo on the list is counted the same way, public or private: making a repo private later needs no change here. Private ones are cloned with the Actions secret `CODE_STATS_TOKEN`: a fine-grained token with **Contents: Read-only**, set here to all of the owner's repos so any repo can be added without touching the token. The collector passes it to `git clone` as an auth header through git's environment config, so it never appears in the command line or logs. Without the token, or if GitHub rejects it (expired, revoked), public repos are cloned without it and still counted; only private ones fail, and the run stops with an error rather than show a card missing a repo. **Renew the token before it expires.**

## Common tasks

**Change the repos**: a secret can't be read back, so set the whole list each time.

```sh
gh secret set CODE_STATS_REPOS --body "Tianbo-Qiu/wheels,Tianbo-Qiu/noosphere,Tianbo-Qiu/whoopctl"
```

The card picks it up on the next run.

**Update now**: Actions tab → *code stats* → *Run workflow*.

**Run locally**:

```sh
cd collector
export CODE_STATS_REPOS="Tianbo-Qiu/wheels,Tianbo-Qiu/noosphere,Tianbo-Qiu/whoopctl"
go run . -root ..
```

This rewrites `assets/code-report.svg` in the repo, just like CI. Private repos need `CODE_STATS_TOKEN` in the environment (`export CODE_STATS_TOKEN="$(gh auth token)"` works for your own repos).

**Preview a different time** (e.g. a quiet day) without touching the real card: point `-root` at a scratch copy.

```sh
mkdir -p /tmp/preview && cp -r stats /tmp/preview/
(cd collector && go run . -root /tmp/preview -now 2026-10-19T10:17:00-07:00)
open /tmp/preview/assets/code-report.svg
```

Edit `collector/lang.go` to change purpose rules or exclusions. Edit `collector/linguist/generate.rb` and regenerate the lookup to change how shared extensions are resolved.

**Change the look**: `collector/render.go`. The AI logo row is `collector/logos.go`.

**Tests**: `cd collector && go test ./...`

### Optional: update right after a push

Instead of waiting up to 4 hours, a tracked repo can ping this workflow on every push to its default branch:

1. Create a fine-grained token for `Tianbo-Qiu/Tianbo-Qiu` with **Contents: Read and write** (needed to send `repository_dispatch`).
2. In each tracked repo, add it as the secret `PROFILE_DISPATCH_TOKEN` and add this workflow:

```yaml
name: notify profile
on:
  push:
    branches: [main]
jobs:
  notify:
    runs-on: ubuntu-latest
    steps:
      - run: |
          curl -fsS -X POST \
            -H "Authorization: Bearer ${{ secrets.PROFILE_DISPATCH_TOKEN }}" \
            -H "Accept: application/vnd.github+json" \
            https://api.github.com/repos/Tianbo-Qiu/Tianbo-Qiu/dispatches \
            -d '{"event_type":"code-push"}'
```

## Known limits

- **Fonts**: an SVG shown as an image can't load web fonts. The condensed figures use a Barlow Condensed subset inlined in the SVG; small labels use the viewer's monospace font (SF Mono / Menlo / Consolas).
- **Theme**: one light card for both GitHub themes; it reads as a printed sheet on a dark page.
- **Motion** is limited to the bars. The figures are visible in static previews. The SVG respects reduced motion.
