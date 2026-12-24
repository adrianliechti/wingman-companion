package server

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/adrianliechti/wingman-companion/pkg/download"
	"github.com/adrianliechti/wingman-companion/pkg/settings"
	engine "github.com/adrianliechti/wingman-engine"
)

const packageRoute = "/api/local/package"

// Use the engine's deterministic demo checkpoint. It exercises the actual
// packer, scanner and gateway without downloading or opening a user model.
func packageServer(t *testing.T) *Server {
	t.Helper()
	t.Setenv("WINGMAN_HOME", t.TempDir())
	s, store := newTestServer(t)
	t.Cleanup(s.Close)
	root := s.opts.Models.Dir
	t.Setenv("WINGMAN_MODELS", root)
	tiny := filepath.Join(root, "tiny")
	dir, err := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", "{{.Dir}}", "github.com/adrianliechti/wingman-engine").Output()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "run", "-C", strings.TrimSpace(string(dir)), "./testdata/tiny.go", tiny)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("tiny fixture: %s: %v", out, err)
	}
	s.opts.Downloads = download.New(root, nil)
	t.Cleanup(s.opts.Downloads.Close)
	st := settings.Default()
	st.Server.Address = "127.0.0.1:0"
	st.Providers = []settings.Provider{{ID: "source", Type: settings.TypeLocal, Local: &settings.Local{Model: "my-model", Path: tiny, Backend: "cpu", Bits: 4}}}
	if _, err := store.Save(st); err != nil {
		t.Fatal(err)
	}
	s.opts.Apply = func(st settings.Settings) error {
		return s.opts.Gateway.ApplyWithDiscovered(st, s.opts.Models.Scan())
	}
	if err := s.opts.Apply(store.Get()); err != nil {
		t.Fatal(err)
	}
	return s
}

func packageCall(t *testing.T, s *Server, method, suffix, body string, want int) string {
	t.Helper()
	code, text := call(t, s, method, packageRoute+suffix, body)
	if code != want {
		t.Fatalf("%s %s returned %d, wanted %d: %s", method, suffix, code, want, text)
	}
	return text
}

func finishPackage(t *testing.T, s *Server, want string) packageStatus {
	t.Helper()
	s.packages.mu.Lock()
	done := s.packages.done
	s.packages.mu.Unlock()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("package operation stalled")
	}
	var job packageStatus
	body := packageCall(t, s, "GET", "", "", 200)
	if err := json.Unmarshal([]byte(body), &job); err != nil || job.State != want || job.ID == "" {
		t.Fatalf("expected %s, received %s", want, body)
	}
	return job
}

func TestPackageLifecycle(t *testing.T) {
	s := packageServer(t)
	dir := filepath.Join(s.opts.Models.Dir, "mixed")
	const request = `{"source":"tiny","name":"mixed","bits":8,"expert_bits":4,"expert_group_size":64,"table":"int4"}`
	var plan packagePlan
	data := packageCall(t, s, "POST", "/preview", request, 200)
	if err := json.Unmarshal([]byte(data), &plan); err != nil || plan.OutputBytes == 0 || plan.TableBytes == 0 {
		t.Fatal(data)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal("preview wrote an output")
	}
	packageCall(t, s, "POST", "", request, 200)
	result := finishPackage(t, s, "complete")
	if result.OutputBytes != plan.OutputBytes || result.Total == 0 || result.Written != result.Total {
		t.Fatalf("plan and result differ: %s, %+v", data, result)
	}
	if _, ok := s.opts.Locals.Model("mixed"); !ok {
		t.Fatal("package wasn't published to the gateway")
	}
	code, text := call(t, s, "GET", "/api/local/discovered", "")
	var scanned struct {
		Models []discovered `json:"models"`
	}
	if code != 200 || json.Unmarshal([]byte(text), &scanned) != nil || len(scanned.Models) != 2 {
		t.Fatal(text)
	}
	p := scanned.Models[0]
	if !p.Served || p.Name != "mixed" || p.Package == nil || p.CanPack || p.Defaults.Bits != 0 ||
		p.Package.ExpertGroupSize != 64 || p.Package.Bits != 8 || p.Package.Table != "int4" ||
		p.WeightBytes[0] != plan.WeightBytes || p.TableBytes != plan.TableBytes || len(p.Bits) != 1 {
		t.Fatalf("incorrect package settings: %+v", p)
	}
	packageCall(t, s, "POST", "", request, 400)
	packageCall(t, s, "POST", "", `{"source":"mixed","name":"twice","bits":4}`, 400)
	packageCall(t, s, "POST", "", `{"source":"tiny","verify":true}`, 400)
	packageCall(t, s, "POST", "", `{"source":"mixed","verify":true}`, 200)
	verified := finishPackage(t, s, "complete")
	if !verified.Verify || verified.ID == result.ID {
		t.Fatal(verified)
	}
	packageCall(t, s, "DELETE", "/"+result.ID, "", 409)
	packageCall(t, s, "DELETE", "/"+verified.ID, "", 200)
	if s.packages.job.ID != "" {
		t.Fatal("dismissal didn't clear the completed job")
	}

	// Full verification must cover data that a header scan doesn't read.
	f, err := os.OpenFile(filepath.Join(dir, "weights-00001.wm"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := f.ReadAt(b[:], 0); err != nil {
		t.Fatal(err)
	}
	b[0] ^= 1
	if _, err := f.WriteAt(b[:], 0); err != nil {
		t.Fatal(err)
	}
	f.Close()
	packageCall(t, s, "POST", "", `{"source":"mixed","verify":true}`, 200)
	if j := finishPackage(t, s, "failed"); !strings.Contains(j.Error, "checksum") {
		t.Fatalf("unexpected verification result: %+v", j)
	}
	if _, err := os.Stat(filepath.Join(s.opts.Models.Dir, "tiny", "config.json")); err != nil {
		t.Fatal("source removed")
	}
}

func TestPackageRequestSafety(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"", ".", "..", "../x", "a/b", `a\b`, ".partial", "x-assistant", "bad:", " x", "x.", "  "} {
		if _, err := packagePath(root, name); err == nil {
			t.Errorf("accepted output %q", name)
		}
	}
	if err := os.Symlink(filepath.Join(root, "no-such-dir"), filepath.Join(root, "link")); err == nil {
		if _, err := packagePath(root, "link"); err == nil {
			t.Error("accepted a dangling symlink")
		}
	}
	s := packageServer(t)
	for _, body := range []string{
		`{"source":"../tiny","name":"unsafe"}`,
		`{"source":"tiny","name":"my-model"}`,
		`{"source":"tiny","name":"tiny"}`,
		`{"source":"tiny","name":"example","bits":6}`,
		`{"source":"tiny","name":"example","bits":8,"expert_group_size":64}`,
		`{"source":"tiny","name":"example","bits":4,"profile":"auto","backend":"cpu"}`,
		`{"source":"tiny","name":"example","bits":4,"profile":"auto","backend":"cpu","budget_mib":-3}`,
	} {
		packageCall(t, s, "POST", "", body, 400)
	}
}

func TestPackageCalibrationAndCancellation(t *testing.T) {
	s := packageServer(t)
	const body = `{"source":"tiny","name":"tuned","bits":4,"profile":"auto","budget_mib":1,"backend":"cpu","calibration":"private sample text","table":"fp8"}`
	out := packageCall(t, s, "POST", "/preview", body, 200)
	var plan packagePlan
	if json.Unmarshal([]byte(out), &plan) != nil || plan.ReferenceBytes < plan.WeightBytes || plan.MaxOutputBytes < plan.OutputBytes || strings.Contains(out, "private") {
		t.Fatal(out)
	}

	// Hold the reference allocation to make cancellation deterministic.
	release, err := s.opts.Locals.ReserveCalibration(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	out = packageCall(t, s, "POST", "", body, 200)
	var job packageStatus
	if json.Unmarshal([]byte(out), &job) != nil || job.State != "waiting" || strings.Contains(out, "private") {
		t.Fatal(out)
	}
	packageCall(t, s, "POST", "", body, 409)
	for _, op := range []struct{ method, path string }{
		{"POST", "/api/local/downloads/not-a-real-model"},
		{"DELETE", "/api/local/downloads/not-a-real-model/files"},
	} {
		if code, msg := call(t, s, op.method, op.path, ""); code != 409 || !strings.Contains(msg, "package") {
			t.Fatalf("%s: %d %s", op.method, code, msg)
		}
	}
	packageCall(t, s, "DELETE", "/"+job.ID, "", 200)
	finishPackage(t, s, "cancelled")
	if items, _ := os.ReadDir(s.opts.Models.Dir); len(items) != 1 {
		t.Fatalf("cancelled job changed directory: %v", items)
	}
	release()
	packageCall(t, s, "POST", "", body, 200)
	finishPackage(t, s, "complete")
	if err := engine.VerifyPack(context.Background(), filepath.Join(s.opts.Models.Dir, "tuned")); err != nil {
		t.Fatal(err)
	}
	if text := packageCall(t, s, "GET", "", "", 200); strings.Contains(text, "private") {
		t.Fatal("calibration leaked")
	}

	// Closing the app must cancel an in-flight job, wait for cleanup,
	// and prohibit new work even when the source is still available.
	release, err = s.opts.Locals.ReserveCalibration(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	next := strings.Replace(body, "tuned", "interrupted", 1)
	packageCall(t, s, "POST", "", next, 200)
	s.Close()
	finishPackage(t, s, "cancelled")
	packageCall(t, s, "POST", "", next, 503)
	if items, err := os.ReadDir(s.opts.Models.Dir); err != nil || len(items) != 2 {
		t.Fatalf("shutdown left temporary output: %v, %v", items, err)
	}
}
