package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tianbo-Qiu/Tianbo-Qiu/collector/activity"
)

func TestRefreshKeepsCodeSnapshot(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"assets", "stats"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2027, 1, 2, 8, 0, 0, 0, time.UTC)
	r := buildReport(testRepos(nil), nil, now, time.UTC, "me")
	path := filepath.Join(root, "assets", "code-report.svg")
	if err := os.WriteFile(path, []byte(render(r)), 0644); err != nil {
		t.Fatal(err)
	}
	today := "2027-01-02"
	if err := writeActivity(root, activity.Days{activity.Start: {Turns: 7}}, today); err != nil {
		t.Fatal(err)
	}
	if err := writeActivity(root, activity.Days{today: {Turns: 1}}, today); err != nil {
		t.Fatal(err)
	}
	if err := writeActivity(root, activity.Days{today: {Tools: 1}}, today); err == nil {
		t.Fatal("accepted a drop in turns")
	}
	r.Activity = activity.Counts{Turns: 8}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != render(r) {
		t.Fatalf("local refresh differs from full render: %v", err)
	}
}
