package server

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/adrianliechti/wingman-companion/pkg/local"
	engine "github.com/adrianliechti/wingman-engine"
)

// Only the source folder name and a new sibling name cross the desktop API.
// The client cannot select arbitrary input, cache or output paths.
type packageRequest struct {
	Source          string `json:"source"`
	Name            string `json:"name"`
	Verify          bool   `json:"verify"`
	Profile         string `json:"profile"`
	Bits            int    `json:"bits"`
	ExpertBits      int    `json:"expert_bits"`
	ExpertGroupSize int    `json:"expert_group_size"`
	Table           string `json:"table"`
	Calibration     string `json:"calibration"`
	BudgetMiB       int64  `json:"budget_mib"`
	Backend         string `json:"backend"`
}

type packagePlan struct {
	SourceBytes    int64 `json:"source_bytes"`
	OutputBytes    int64 `json:"output_bytes"`
	WeightBytes    int64 `json:"weight_bytes"`
	TableBytes     int64 `json:"table_bytes"`
	FreeBytes      int64 `json:"free_bytes"` // -1 if unknown
	ReferenceBytes int64 `json:"reference_bytes,omitempty"`
	MaxOutputBytes int64 `json:"max_output_bytes,omitempty"`

	source, output string
	opts           engine.PackOptions
}

func packagePath(root, name string) (string, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name || strings.ContainsAny(name, "/\\:*?\"<>|\x00") ||
		strings.TrimSpace(name) != name || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") ||
		strings.HasSuffix(name, "-assistant") || local.SuggestModelID(name) == "" {
		return "", errors.New("choose a new folder name without path separators or an assistant suffix")
	}
	dest := filepath.Join(root, name)
	if _, err := os.Lstat(dest); err == nil {
		return "", errors.New("that folder already exists. Choose a different name")
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return dest, nil
}

func (s *Server) planPackage(ctx context.Context, in packageRequest) (packagePlan, error) {
	var p packagePlan
	scanner := s.opts.Models
	found := scanner.Scan()
	n := slices.IndexFunc(found, func(f local.Found) bool { return f.Name == in.Source })
	if n < 0 || !found[n].Supported {
		return p, errors.New("choose an installed model from the models folder")
	}
	f := found[n]
	p.source = f.Path
	if in.Verify {
		if f.Package == nil {
			return p, errors.New("verification requires a Wingman package")
		}
		return p, nil
	}
	if !f.CanPack {
		return p, errors.New("only original Qwen4 and Gemma 4 snapshots can be packed")
	}

	dest, err := packagePath(scanner.Dir, in.Name)
	if err != nil {
		return p, err
	}
	model := local.SuggestModelID(in.Name)
	for _, other := range found {
		if other.SuggestedModel == model {
			return p, errors.New("a model already uses that name")
		}
	}
	for _, provider := range s.opts.Settings.Get().Providers {
		if slices.Contains(provider.ModelIDs(), model) || provider.Local != nil && filepath.Clean(provider.Local.Path) == dest {
			return p, errors.New("a saved provider already uses that name or folder")
		}
	}

	p.output = dest
	o := engine.PackOptions{
		Bits: in.Bits, ExpertBits: in.ExpertBits, ExpertGroupSize: in.ExpertGroupSize,
		Table: in.Table, Profile: in.Profile,
	}
	if in.Profile == "auto" {
		if in.Bits != 4 || in.BudgetMiB < 0 || in.BudgetMiB > (1<<43)-1 || len(in.Calibration) > engine.MaxCalibrationBytes {
			return p, errors.New("calibration requires 4-bit dense weights, a valid budget and at most 64 KiB of text")
		}
		if in.Backend != "metal" && in.Backend != "cuda" && in.Backend != "cpu" {
			return p, errors.New("choose a calibration device")
		}
		o.Backend, o.BudgetBytes, o.Calibration = in.Backend, in.BudgetMiB<<20, in.Calibration
	}
	p.opts = o
	// A dry run of auto itself would load the model and run inference on
	// every edit. Bound it by its INT4 baseline and dense INT8 reference.
	dry := o
	dry.DryRun = true
	if in.Profile == "auto" {
		dry.Profile, dry.Backend, dry.Calibration, dry.BudgetBytes = "uniform", "", "", 0
		if dry.ExpertBits == 0 && f.Experts4 != nil {
			dry.ExpertBits = 4
		}
	}
	report, err := engine.Pack(ctx, p.source, "", dry)
	if err != nil {
		return p, err
	}
	p.SourceBytes, p.OutputBytes = report.SourceBytes, report.OutputBytes
	p.WeightBytes, p.TableBytes = report.WeightBytes, report.DiskEmbeddingBytes
	p.FreeBytes = freeSpace(scanner.Dir)
	if in.Profile == "auto" {
		dry.Bits = 8
		ref, err := engine.Pack(ctx, p.source, "", dry)
		if err != nil {
			return p, err
		}
		p.ReferenceBytes, p.MaxOutputBytes = ref.WeightBytes, ref.OutputBytes
	}
	return p, nil
}

func (s *Server) handlePackagePreview(w http.ResponseWriter, r *http.Request) {
	var in packageRequest
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	p, err := s.planPackage(r.Context(), in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, p)
}

type packageStatus struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Verify      bool   `json:"verify,omitempty"`
	Written     int64  `json:"written,omitempty"`
	Total       int64  `json:"total,omitempty"`
	OutputBytes int64  `json:"output_bytes,omitempty"`
	Error       string `json:"error,omitempty"`
}

// One job outlives the Settings window. Only its progress and result are
// retained for the UI. Calibration text stays in the worker's input.
type packageJobs struct {
	mu     sync.Mutex
	job    packageStatus
	cancel context.CancelFunc
	done   chan struct{}
	closed bool
}

func (q *packageJobs) active() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.cancel != nil
}

func (s *Server) handlePackageStatus(w http.ResponseWriter, r *http.Request) {
	q := &s.packages
	q.mu.Lock()
	job := q.job
	q.mu.Unlock()
	writeJSON(w, job)
}

func (s *Server) handlePackageStart(w http.ResponseWriter, r *http.Request) {
	var in packageRequest
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// Serialize with download starts and removals. Never hold this lock
	// while writing shards or waiting for memory.
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if s.packages.active() || s.opts.Downloads != nil && s.opts.Downloads.Active() {
		writeError(w, http.StatusConflict, errors.New("wait for the current operation to finish or pause the download"))
		return
	}
	p, err := s.planPackage(r.Context(), in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if p.ReferenceBytes > 0 && (p.opts.BudgetBytes < p.WeightBytes || strings.TrimSpace(in.Calibration) == "") {
		writeError(w, http.StatusBadRequest, errors.New("provide sample text and a decoder budget large enough for the 4-bit baseline"))
		return
	}
	if !in.Verify && p.FreeBytes >= 0 && p.OutputBytes > p.FreeBytes {
		writeError(w, http.StatusInsufficientStorage, errors.New("not enough free space in the models folder"))
		return
	}

	job := packageStatus{ID: rand.Text(), Name: in.Name, State: "preparing", Verify: in.Verify}
	if in.Verify {
		job.Name, job.State = in.Source, "verifying"
	} else if p.ReferenceBytes > 0 {
		job.State = "waiting"
	}
	q := &s.packages
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		writeError(w, http.StatusServiceUnavailable, errors.New("Wingman is shutting down"))
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	q.job, q.cancel, q.done = job, cancel, make(chan struct{})
	q.mu.Unlock()
	go func() {
		defer cancel()
		result, err := s.runPackage(ctx, p)
		q.mu.Lock()
		defer q.mu.Unlock()
		switch {
		case err == nil:
			q.job.State, q.job.OutputBytes = "complete", result.OutputBytes
		case errors.Is(err, context.Canceled):
			q.job.State = "cancelled"
		default:
			q.job.State, q.job.Error = "failed", err.Error()
		}
		q.cancel = nil
		close(q.done)
	}()
	writeJSON(w, job)
}

func (s *Server) runPackage(ctx context.Context, p packagePlan) (report engine.PackReport, err error) {
	// Unlike HTTP handlers, this background worker runs outside net/http's
	// recovery boundary. Report an engine panic like a failed model load.
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("package operation failed: %v", r)
		}
	}()
	if p.output == "" {
		return engine.PackReport{}, engine.VerifyPack(ctx, p.source)
	}
	q := &s.packages
	update := func(state string, written, total int64) {
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.job.State != "cancelling" {
			q.job.State, q.job.Written, q.job.Total = state, written, total
		}
	}
	var release func()
	if p.ReferenceBytes > 0 {
		release, err = s.opts.Locals.ReserveCalibration(ctx, p.ReferenceBytes)
		if err != nil {
			return engine.PackReport{}, err
		}
		defer release()
		update("calibrating", 0, 0)
	}
	p.opts.Progress = func(written, total int64) {
		if release != nil {
			release()
		}
		if written == total {
			update("verifying", written, total)
		} else {
			update("writing", written, total)
		}
	}
	report, err = engine.Pack(ctx, p.source, p.output, p.opts)
	if err == nil {
		s.settingsMu.Lock()
		defer s.settingsMu.Unlock()
		if err := s.opts.Apply(s.opts.Settings.Get()); err != nil {
			return report, fmt.Errorf("package created, but refreshing models failed: %w", err)
		}
	}
	return report, err
}

func (s *Server) handlePackageCancel(w http.ResponseWriter, r *http.Request) {
	q := &s.packages
	q.mu.Lock()
	if q.job.ID != r.PathValue("id") {
		q.mu.Unlock()
		writeError(w, http.StatusConflict, errors.New("this package operation is no longer current"))
		return
	}
	if q.cancel != nil {
		q.job.State = "cancelling"
		q.cancel()
	} else {
		q.job = packageStatus{}
	}
	job := q.job
	q.mu.Unlock()
	writeJSON(w, job)
}

// Close waits for the engine to clean up any in-progress staging directory.
func (s *Server) Close() {
	q := &s.packages
	q.mu.Lock()
	q.closed = true
	if q.cancel != nil {
		q.cancel()
	}
	done := q.done
	q.mu.Unlock()
	if done != nil {
		<-done
	}
}
