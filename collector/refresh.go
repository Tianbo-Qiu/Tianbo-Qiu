package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tianbo-Qiu/Tianbo-Qiu/collector/activity"
)

// refreshActivity is a local-only path. Keep the code snapshot produced by
// Actions because the private repo list is unavailable on the laptop.
func refreshActivity(root string, now time.Time) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	days, err := activity.Collect(filepath.Join(home, ".codex", "sessions"), filepath.Join(home, ".local", "share", "opencode", "opencode.db"), now)
	if err != nil {
		return err
	}
	return writeActivity(root, days, now.Format(time.DateOnly))
}

func writeActivity(root string, days activity.Days, today string) error {
	path := filepath.Join(root, "stats", "activity.json")
	old, err := activity.Load(path)
	if err != nil {
		return err
	}
	// Don't silently lower a day after one of the tools purges its logs.
	for day, prev := range old {
		n, ok := days[day]
		if !ok {
			days[day] = prev
			continue
		}
		if n.Input < prev.Input || n.Output < prev.Output || n.Reasoning < prev.Reasoning || n.Tools < prev.Tools || n.Turns < prev.Turns || n.ActiveMS < prev.ActiveMS {
			return fmt.Errorf("partial data for %s, leaving snapshot unchanged", day)
		}
	}
	data, err := json.MarshalIndent(days, "", "  ")
	if err != nil {
		return err
	}
	card := filepath.Join(root, "assets", "code-report.svg")
	svg, err := os.ReadFile(card)
	if err != nil {
		return err
	}
	before, rest, ok := strings.Cut(string(svg), `<g id="agent-activity">`)
	_, after, closed := strings.Cut(rest, "</g>")
	if !ok || !closed {
		return errors.New("missing agent activity panel in code-report.svg")
	}
	updated := before + renderActivity(days.Total(today)) + after
	if err := save(path, append(data, '\n')); err != nil {
		return err
	}
	return save(card, []byte(updated))
}

func save(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".activity-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0644); err != nil {
		f.Close()
		return err
	}
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
