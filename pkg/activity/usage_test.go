package activity

import (
	"path/filepath"
	"testing"
	"time"
)

func TestUsageCountsFinishedRequestsByDayAndModel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	u, err := OpenUsage(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 20, 15, 0, 0, 0, time.Local)
	u.now = func() time.Time { return now }

	u.Add(Record{Time: now, Model: "a", Provider: "Local", State: StateDone, InputTokens: 10, OutputTokens: 5})
	u.Add(Record{Time: now, Model: "a", State: StateError})
	u.Add(Record{Time: now.AddDate(0, 0, -1), Model: "b", State: StateDone, OutputTokens: 7})

	today := u.Since(1)
	if len(today) != 1 {
		t.Fatalf("today = %+v, want one row", today)
	}
	if r := today[0]; r.Model != "a" || r.Provider != "Local" || r.Requests != 2 || r.Errors != 1 || r.InputTokens != 10 || r.OutputTokens != 5 {
		t.Fatalf("today = %+v", r)
	}
	if rows := u.Since(2); len(rows) != 2 || rows[1].Model != "b" {
		t.Fatalf("two days = %+v", rows)
	}

	// Counts survive a restart.
	u.Close()
	again, err := OpenUsage(path)
	if err != nil {
		t.Fatal(err)
	}
	again.now = u.now
	if rows := again.Since(2); len(rows) != 2 || rows[0].Requests != 2 {
		t.Fatalf("reopened = %+v", rows)
	}
}

func TestUsageDropsOldDays(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	u, _ := OpenUsage(path)
	now := time.Date(2026, 12, 20, 15, 0, 0, 0, time.Local)
	u.now = func() time.Time { return now }

	u.Add(Record{Time: now.AddDate(0, 0, -UsageDays), Model: "old", State: StateDone})
	u.Add(Record{Time: now, Model: "new", State: StateDone})
	u.Close()

	again, _ := OpenUsage(path)
	again.now = u.now
	if rows := again.Since(UsageDays + 10); len(rows) != 1 || rows[0].Model != "new" {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestHubCountsUsageWhenARequestEnds(t *testing.T) {
	h := New(10)
	h.Usage, _ = OpenUsage("")

	r := &Record{Time: time.Now(), Model: "m", State: StateRunning}
	h.add(r)
	h.update(r, func(r *Record) { r.OutputTokens = 3 })
	if rows := h.Usage.Since(1); len(rows) != 0 {
		t.Fatalf("counted a running request: %+v", rows)
	}
	h.update(r, func(r *Record) { r.State = StateDone })
	h.update(r, func(r *Record) {}) // a later update counts nothing more
	if rows := h.Usage.Since(1); len(rows) != 1 || rows[0].Requests != 1 || rows[0].OutputTokens != 3 {
		t.Fatalf("rows = %+v", rows)
	}
}
