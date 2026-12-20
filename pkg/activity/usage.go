package activity

import (
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// UsageDays is how many days of usage are kept: a year of full weeks, as
// the activity calendar shows it.
const UsageDays = 371

// UsageRow counts one model's finished requests on one day (local time).
type UsageRow struct {
	Date     string `json:"date"` // 2006-01-02
	Model    string `json:"model"`
	Provider string `json:"provider,omitempty"`

	Requests     int `json:"requests"`
	Errors       int `json:"errors"`
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	CachedTokens int `json:"cached_tokens,omitempty"`
}

// Usage keeps daily request and token counts per model in a file, so they
// outlast the app. Clearing the activity log leaves them alone.
type Usage struct {
	path string
	now  func() time.Time

	mu      sync.Mutex
	rows    map[usageKey]*UsageRow
	pending *time.Timer // a save scheduled after changes
	closed  bool
}

type usageKey struct{ date, model string }

// saveDelay batches the writes of a busy minute into one.
const saveDelay = 5 * time.Second

// OpenUsage reads the usage file; a missing file starts empty. An empty
// path keeps usage in memory only.
func OpenUsage(path string) (*Usage, error) {
	u := &Usage{path: path, now: time.Now, rows: map[usageKey]*UsageRow{}}

	if path == "" {
		return u, nil
	}

	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return u, nil
	}
	if err != nil {
		return nil, err
	}

	var rows []UsageRow
	if err := json.Unmarshal(data, &rows); err != nil {
		// A damaged file must not keep the app from starting; it is
		// replaced on the next save.
		slog.Warn("ignoring unreadable usage file", "path", path, "error", err)
		return u, nil
	}
	for _, r := range rows {
		u.rows[usageKey{r.Date, r.Model}] = &r
	}
	u.pruneLocked()
	return u, nil
}

// Add counts a finished request on the day it started.
func (u *Usage) Add(r Record) {
	if u == nil {
		return
	}

	u.mu.Lock()
	defer u.mu.Unlock()

	key := usageKey{r.Time.Local().Format(time.DateOnly), r.Model}
	row, ok := u.rows[key]
	if !ok {
		row = &UsageRow{Date: key.date, Model: key.model}
		u.rows[key] = row
	}
	if r.Provider != "" {
		row.Provider = r.Provider
	}
	row.Requests++
	if r.State == StateError {
		row.Errors++
	}
	row.InputTokens += r.InputTokens
	row.OutputTokens += r.OutputTokens
	row.CachedTokens += r.CachedTokens

	u.scheduleLocked()
}

// Since returns the rows from the given number of days back up to today,
// newest day first and the busiest models first within a day. One day is
// today alone.
func (u *Usage) Since(days int) []UsageRow {
	if u == nil {
		return []UsageRow{}
	}

	from := u.now().AddDate(0, 0, 1-max(days, 1)).Format(time.DateOnly)

	u.mu.Lock()
	defer u.mu.Unlock()

	rows := []UsageRow{}
	for _, r := range u.rows {
		if r.Date >= from {
			rows = append(rows, *r)
		}
	}
	slices.SortFunc(rows, func(a, b UsageRow) int {
		return cmp.Or(
			cmp.Compare(b.Date, a.Date),
			cmp.Compare(b.Requests, a.Requests),
			cmp.Compare(a.Model, b.Model),
		)
	})
	return rows
}

// Close writes pending changes.
func (u *Usage) Close() {
	if u == nil {
		return
	}

	u.mu.Lock()
	defer u.mu.Unlock()

	if u.pending != nil {
		u.pending.Stop()
		u.pending = nil
		u.saveLocked()
	}
	u.closed = true
}

func (u *Usage) scheduleLocked() {
	if u.path == "" || u.closed || u.pending != nil {
		return
	}
	u.pending = time.AfterFunc(saveDelay, func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.pending == nil {
			return // Close saved already
		}
		u.pending = nil
		u.saveLocked()
	})
}

func (u *Usage) pruneLocked() {
	oldest := u.now().AddDate(0, 0, 1-UsageDays).Format(time.DateOnly)
	for key := range u.rows {
		if key.date < oldest {
			delete(u.rows, key)
		}
	}
}

// saveLocked replaces the file atomically, so a crash mid-write keeps the
// previous counts.
func (u *Usage) saveLocked() {
	u.pruneLocked()

	rows := make([]UsageRow, 0, len(u.rows))
	for _, r := range u.rows {
		rows = append(rows, *r)
	}
	slices.SortFunc(rows, func(a, b UsageRow) int {
		return cmp.Or(cmp.Compare(a.Date, b.Date), cmp.Compare(a.Model, b.Model))
	})

	data, err := json.MarshalIndent(rows, "", "  ")
	if err == nil {
		err = os.MkdirAll(filepath.Dir(u.path), 0o700)
	}
	if err == nil {
		tmp := u.path + ".tmp"
		if err = os.WriteFile(tmp, data, 0o600); err == nil {
			err = os.Rename(tmp, u.path)
		}
	}
	if err != nil {
		slog.Error("saving usage", "path", u.path, "error", err)
	}
}
