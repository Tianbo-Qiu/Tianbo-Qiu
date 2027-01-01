> Legacy uploader for the 2026 series. The current widget uses [local activity snapshots](../../../docs/how-it-works.md#refresh-agent-activity-locally). Running this old command can still write to GitHub.

# report-tokens

Totals token usage per day for three coding agents on this machine and writes
it to `stats/tokens.json` in the profile repo.

| Tool | Source | Each response counted once by |
|---|---|---|
| Claude Code | session logs, `~/.claude/projects/**/*.jsonl` | request ID |
| Codex | session logs, `~/.codex/sessions/**/rollout-*.jsonl`: each `token_count` event's `last_token_usage` | skipping events that repeat the running total |
| agy | its OpenTelemetry export, recorded by [`agy-otel-sink`](../agy-otel-sink) in `~/.local/state/agy-usage/usage.jsonl` | response ID |

- Counts are split by type: input (uncached), output (thinking included),
  cache write, cache read. Codex's `input_tokens` includes its cached tokens,
  so those are subtracted.
- Each tool keeps its own days under `tools` in `tokens.json`; `days` is their
  sum, which the widget reads. A file from before this split is read as
  Claude's.
- Days are Pacific time, like the rest of the widget.
- Only these daily totals are uploaded: no project names, paths or prompts.
- Tools delete old logs (Claude Code after about 30 days; `agy conversations
  clean` on request). Days already in `tokens.json` keep their numbers, so the
  total keeps growing.
- If any source looks malformed (e.g. Codex cached tokens above its input, or
  agy thinking above output), the run stops and uploads nothing.

## Run it

Needs Go and the GitHub CLI, logged in with write access to the profile repo
(`gh auth login`).

```sh
cd collector
go run ./cmd/report-tokens -dry-run   # print the merged file, upload nothing
go run ./cmd/report-tokens            # update stats/tokens.json on GitHub
```

## agy: record usage with agy-otel-sink

agy can export each model response's usage over OpenTelemetry. `agy-otel-sink`
listens on `127.0.0.1:4319` and appends only time, response ID, model and token
counts to `~/.local/state/agy-usage/usage.jsonl`. It must run whenever agy
does: calls made while it is down are not recorded.

Add to `~/.zshrc`, then restart any running agy sessions:

```sh
export ANTIGRAVITY_OTEL_ENABLED=true
export ANTIGRAVITY_OTEL_LOGS_EXPORTER=otlp
export ANTIGRAVITY_OTEL_EXPORTER_OTLP_PROTOCOL=http/json
export ANTIGRAVITY_OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4319
```

Build it and keep it running with launchd:

```sh
cd collector
go build -o ~/.local/bin/agy-otel-sink ./cmd/agy-otel-sink
```

Save as `~/Library/LaunchAgents/com.tianbo.agy-otel-sink.plist`, replacing
`USER`:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>com.tianbo.agy-otel-sink</string>
  <key>ProgramArguments</key>
  <array><string>/Users/USER/.local/bin/agy-otel-sink</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>/tmp/agy-otel-sink.log</string>
  <key>StandardErrorPath</key><string>/tmp/agy-otel-sink.log</string>
</dict>
</plist>
```

```sh
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.tianbo.agy-otel-sink.plist
```

### Earlier agy history (once)

Calls from before the sink ran exist only in agy's conversation databases,
whose format is undocumented. Import them once, the day after the sink starts
(only finished days are imported, and calls found in both places count once):

```sh
go run ./cmd/report-tokens -agy-backfill -dry-run   # check, then without -dry-run
```

The import copies each database to a temporary folder and reads the copy, so
agy's files are never opened. It stops if any record doesn't fit the expected
layout.

`go run ./cmd/report-tokens -agy-check` compares calls found in both the export
and the databases. Run it after a session with long context: it settles whether
agy's exported `input_tokens` includes cache reads (the databases keep them
apart). If it does, set `AgyInputIncludesCache = true` in `tokenlog/agy.go`.

## Daily job (launchd)

Build it once, then load a job that runs at 23:30 every day. If the Mac is
asleep then, launchd runs it on wake.

```sh
cd collector
go build -o ~/.local/bin/report-tokens ./cmd/report-tokens
```

Save as `~/Library/LaunchAgents/com.tianbo.report-tokens.plist`, replacing
`USER` with your macOS user name:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>com.tianbo.report-tokens</string>
  <key>ProgramArguments</key>
  <array><string>/Users/USER/.local/bin/report-tokens</string></array>
  <key>EnvironmentVariables</key>
  <dict><key>PATH</key><string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin</string></dict>
  <key>StartCalendarInterval</key>
  <dict><key>Hour</key><integer>23</integer><key>Minute</key><integer>30</integer></dict>
  <key>StandardOutPath</key><string>/tmp/report-tokens.log</string>
  <key>StandardErrorPath</key><string>/tmp/report-tokens.log</string>
</dict>
</plist>
```

```sh
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.tianbo.report-tokens.plist
launchctl kickstart gui/$(id -u)/com.tianbo.report-tokens   # run once now
tail /tmp/report-tokens.log
```

`PATH` must include the directory holding `gh`. To stop the job:
`launchctl bootout gui/$(id -u)/com.tianbo.report-tokens`.
