package local

import (
	"context"
	"errors"
	"iter"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	engine "github.com/adrianliechti/wingman-engine"
	"github.com/adrianliechti/wingman/pkg/provider"
)

type fakeEngine struct {
	*engine.Engine
	dir    string
	opts   engine.Options
	closed atomic.Bool
	gate   chan struct{} // when set, Generate blocks until closed
}

func (e *fakeEngine) Generate(ctx context.Context, r engine.Request) iter.Seq2[engine.Chunk, error] {
	return func(yield func(engine.Chunk, error) bool) {
		if e.gate != nil {
			select {
			case <-e.gate:
			case <-ctx.Done():
				yield(engine.Chunk{}, ctx.Err())
				return
			}
		}
		if !yield(engine.Chunk{Text: "OK"}, nil) {
			return
		}
		yield(engine.Chunk{Finish: engine.EndTurn, InputTokens: 3, OutputTokens: 1}, nil)
	}
}

func (e *fakeEngine) StreamsThinking() bool { return false }
func (e *fakeEngine) Close()                { e.closed.Store(true) }

type fakeOpener struct {
	mu      sync.Mutex
	opened  []*fakeEngine
	fail    error
	delay   time.Duration
	gate    chan struct{}
	pending atomic.Int32
}

func (o *fakeOpener) open(dir string, opts engine.Options) (Engine, error) {
	o.pending.Add(1)
	defer o.pending.Add(-1)

	if o.delay > 0 {
		time.Sleep(o.delay)
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	if o.fail != nil {
		return nil, o.fail
	}

	e := &fakeEngine{dir: dir, opts: opts, gate: o.gate}
	o.opened = append(o.opened, e)
	return e, nil
}

func (o *fakeOpener) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.opened)
}

func complete(t *testing.T, m *Manager, id string) (string, error) {
	t.Helper()
	lm, ok := m.Model(id)
	if !ok {
		t.Fatalf("model %s not configured", id)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	msgs := []provider.Message{provider.UserMessage("hi")}

	var text string
	for c, err := range lm.Complete(ctx, msgs, &provider.CompleteOptions{}) {
		if err != nil {
			return "", err
		}
		if c.Message != nil {
			text += c.Message.Text()
		}
	}
	return text, nil
}

func state(m *Manager, id string) State {
	for _, s := range m.Statuses() {
		if s.Model == id {
			return s.State
		}
	}
	return ""
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestLoadsOnFirstRequest(t *testing.T) {
	o := &fakeOpener{}
	m := NewManager(o.open)
	defer m.Close(t.Context())

	m.Sync(1<<30, []Config{{Model: "a", MemoryBytes: 1 << 30, Path: "/a"}})

	if got := state(m, "a"); got != StateUnloaded {
		t.Fatalf("state before request = %s", got)
	}

	text, err := complete(t, m, "a")
	if err != nil {
		t.Fatal(err)
	}
	if text != "OK" {
		t.Fatalf("text = %q", text)
	}
	if got := state(m, "a"); got != StateReady {
		t.Fatalf("state after request = %s", got)
	}

	// A second request reuses the engine.
	if _, err := complete(t, m, "a"); err != nil {
		t.Fatal(err)
	}
	if o.count() != 1 {
		t.Fatalf("opened %d times", o.count())
	}
}

func TestConcurrentRequestsShareOneLoad(t *testing.T) {
	o := &fakeOpener{delay: 50 * time.Millisecond}
	m := NewManager(o.open)
	defer m.Close(t.Context())

	m.Sync(1<<30, []Config{{Model: "a", MemoryBytes: 1 << 30, Path: "/a"}})

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := complete(t, m, "a"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	if o.count() != 1 {
		t.Fatalf("opened %d times", o.count())
	}
}

func TestIdleTimeoutUnloads(t *testing.T) {
	o := &fakeOpener{}
	m := NewManager(o.open)
	defer m.Close(t.Context())

	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	m.mu.Lock()
	m.now = func() time.Time { return time.Unix(0, clock.Load()) }
	m.mu.Unlock()

	m.Sync(1<<30, []Config{{Model: "a", MemoryBytes: 1 << 30, Path: "/a", IdleTimeout: time.Minute}})

	if _, err := complete(t, m, "a"); err != nil {
		t.Fatal(err)
	}

	clock.Add(int64(2 * time.Minute))

	// The reaper runs every few seconds.
	waitForReap(t, m)

	waitFor(t, "unload", func() bool { return state(m, "a") == StateUnloaded })
	if !o.opened[0].closed.Load() {
		t.Fatal("engine was not closed")
	}

	// The next request loads it again.
	if _, err := complete(t, m, "a"); err != nil {
		t.Fatal(err)
	}
	if o.count() != 2 {
		t.Fatalf("opened %d times", o.count())
	}
}

// waitForReap runs one reaper pass immediately instead of waiting for the ticker.
func waitForReap(t *testing.T, m *Manager) {
	t.Helper()
	m.mu.Lock()
	now := m.now()
	for _, lm := range m.models {
		if lm.state == StateReady && lm.refs == 0 && lm.cfg.IdleTimeout > 0 && now.Sub(lm.lastUsed) >= lm.cfg.IdleTimeout {
			m.unloadLocked(lm)
		}
	}
	m.mu.Unlock()
}

func TestEvictsLeastRecentlyUsed(t *testing.T) {
	o := &fakeOpener{}
	m := NewManager(o.open)
	defer m.Close(t.Context())

	m.Sync(1<<30, []Config{{Model: "a", MemoryBytes: 1 << 30, Path: "/a"}, {Model: "b", MemoryBytes: 1 << 30, Path: "/b"}})

	if _, err := complete(t, m, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := complete(t, m, "b"); err != nil {
		t.Fatal(err)
	}

	if got := state(m, "a"); got != StateUnloaded {
		t.Fatalf("a = %s, want unloaded", got)
	}
	if got := state(m, "b"); got != StateReady {
		t.Fatalf("b = %s, want ready", got)
	}
	if !o.opened[0].closed.Load() {
		t.Fatal("a's engine was not closed")
	}
}

func TestWaitsForBusyModelBeforeEvicting(t *testing.T) {
	gate := make(chan struct{})
	o := &fakeOpener{gate: gate}
	m := NewManager(o.open)
	defer m.Close(t.Context())

	m.Sync(1<<30, []Config{{Model: "a", MemoryBytes: 1 << 30, Path: "/a"}, {Model: "b", MemoryBytes: 1 << 30, Path: "/b"}})

	aDone := make(chan error, 1)
	go func() {
		_, err := complete(t, m, "a")
		aDone <- err
	}()
	waitFor(t, "a busy", func() bool {
		for _, s := range m.Statuses() {
			if s.Model == "a" && s.Active == 1 {
				return true
			}
		}
		return false
	})

	bDone := make(chan error, 1)
	go func() {
		_, err := complete(t, m, "b")
		bDone <- err
	}()

	time.Sleep(50 * time.Millisecond)
	if got := state(m, "b"); got != StateUnloaded {
		t.Fatalf("b = %s while a is busy", got)
	}
	if err := m.Unload("a"); !errors.Is(err, ErrBusy) {
		t.Fatalf("Unload busy = %v", err)
	}

	close(gate)

	if err := <-aDone; err != nil {
		t.Fatal(err)
	}
	if err := <-bDone; err != nil {
		t.Fatal(err)
	}
	if got := state(m, "a"); got != StateUnloaded {
		t.Fatalf("a = %s, want unloaded", got)
	}
}

func TestLoadErrorIsReportedAndRetried(t *testing.T) {
	o := &fakeOpener{fail: errors.New("bad checkpoint")}
	m := NewManager(o.open)
	defer m.Close(t.Context())

	m.Sync(1<<30, []Config{{Model: "a", MemoryBytes: 1 << 30, Path: "/a"}})

	if _, err := complete(t, m, "a"); err == nil || err.Error() != "bad checkpoint" {
		t.Fatalf("err = %v", err)
	}
	if got := state(m, "a"); got != StateError {
		t.Fatalf("state = %s", got)
	}

	o.mu.Lock()
	o.fail = nil
	o.mu.Unlock()

	if _, err := complete(t, m, "a"); err != nil {
		t.Fatalf("retry: %v", err)
	}
}

func TestSyncKeepsUnchangedAndReleasesRemoved(t *testing.T) {
	o := &fakeOpener{}
	m := NewManager(o.open)
	defer m.Close(t.Context())

	m.Sync(2<<30, []Config{{Model: "a", MemoryBytes: 1 << 30, Path: "/a"}, {Model: "b", MemoryBytes: 1 << 30, Path: "/b"}})

	if _, err := complete(t, m, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := complete(t, m, "b"); err != nil {
		t.Fatal(err)
	}

	// a keeps its engine with a new idle timeout; b is removed.
	m.Sync(2<<30, []Config{{Model: "a", MemoryBytes: 1 << 30, Path: "/a", IdleTimeout: time.Hour}})

	if got := state(m, "a"); got != StateReady {
		t.Fatalf("a = %s", got)
	}
	waitFor(t, "b closed", func() bool { return o.opened[1].closed.Load() })

	// Changing the engine options reloads.
	m.Sync(2<<30, []Config{{Model: "a", MemoryBytes: 1 << 30, Path: "/a", Options: engine.Options{KVBits: 8}}})
	waitFor(t, "old a closed", func() bool { return o.opened[0].closed.Load() })

	if _, err := complete(t, m, "a"); err != nil {
		t.Fatal(err)
	}
	if o.count() != 3 {
		t.Fatalf("opened %d times", o.count())
	}
}

func TestManualLoadAndUnload(t *testing.T) {
	o := &fakeOpener{}
	m := NewManager(o.open)
	defer m.Close(t.Context())

	m.Sync(1<<30, []Config{{Model: "a", MemoryBytes: 1 << 30, Path: "/a"}})

	if err := m.Load("a"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "loaded", func() bool { return state(m, "a") == StateReady })

	if err := m.Unload("a"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "unloaded", func() bool { return state(m, "a") == StateUnloaded })

	if err := m.Load("missing"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("Load missing = %v", err)
	}
}

type waitingRenderer struct{}

func (waitingRenderer) Render(ctx context.Context, _ string, _ *provider.RenderOptions) (*provider.Rendering, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestRendererSharesMemoryBudgetAndReleasesOnCancel(t *testing.T) {
	o := &fakeOpener{}
	m := NewManager(o.open)
	ctx, cancel := context.WithCancel(t.Context())
	defer m.Close(t.Context())
	defer cancel()
	m.Sync(1<<30, []Config{{Model: "chat", MemoryBytes: 1 << 30}, {Model: "paint", MemoryBytes: 1 << 30, Task: "image"}})
	if _, err := complete(t, m, "chat"); err != nil {
		t.Fatal(err)
	}
	paint, _ := m.Model("paint")
	if paint.renderer == nil || !errors.Is(m.Load("paint"), ErrNoPreload) {
		t.Fatal("expected a renderer without a text engine to preload")
	}
	paint.renderer = waitingRenderer{}
	done := make(chan error, 1)
	go func() {
		_, err := paint.Render(ctx, "kite", nil)
		done <- err
	}()
	waitFor(t, "renderer", func() bool { return state(m, "paint") == StateReady })
	if state(m, "chat") != StateUnloaded || o.count() != 1 || !o.opened[0].closed.Load() {
		t.Fatal("renderer did not reclaim the chat model's memory")
	}
	if m.Statuses()[1].Active != 1 || !errors.Is(m.Unload("paint"), ErrBusy) {
		t.Fatal("generation should reserve memory until it finishes")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("render: %v", err)
	}
	waitFor(t, "renderer release", func() bool { return state(m, "paint") == StateUnloaded })
	if _, err := complete(t, m, "chat"); err != nil {
		t.Fatal(err)
	}
}

func TestCloseUnloadsEverything(t *testing.T) {
	o := &fakeOpener{}
	m := NewManager(o.open)

	m.Sync(2<<30, []Config{{Model: "a", MemoryBytes: 1 << 30, Path: "/a"}, {Model: "b", MemoryBytes: 1 << 30, Path: "/b"}})
	complete(t, m, "a")
	complete(t, m, "b")

	m.Close(t.Context())

	for i, e := range o.opened {
		if !e.closed.Load() {
			t.Fatalf("engine %d not closed", i)
		}
	}
}

func TestSuggestModelID(t *testing.T) {
	for in, want := range map[string]string{
		"Qwen4-35B-A3B":              "qwen4-35b-a3b",
		"Muse-Glimmer-1.5-30B-NVFP4": "muse-glimmer-1.5-30b-nvfp4",
		"  weird name (copy) ":       "weird-name-copy",
		"NemoChonk_Nano-95B-A7B":     "nemochonk_nano-95b-a7b",
	} {
		if got := SuggestModelID(in); got != want {
			t.Errorf("SuggestModelID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAutoContextAtLoad(t *testing.T) {
	o := &fakeOpener{}
	m := NewManager(o.open)
	defer m.Close(t.Context())

	calls := 0
	m.Sync(1<<30, []Config{
		{Model: "auto", MemoryBytes: 1 << 30, Path: "/a", AutoContext: func() int { calls++; return 65536 }},
		{Model: "fixed", MemoryBytes: 1 << 30, Path: "/b", Options: engine.Options{Context: 8192}, AutoContext: func() int { return 1 }},
	})

	if calls != 0 {
		t.Fatal("context resolved before the first request")
	}

	for _, id := range []string{"auto", "fixed"} {
		if _, err := complete(t, m, id); err != nil {
			t.Fatal(err)
		}
	}

	want := map[string]int{"/a": 65536, "/b": 8192}
	for _, e := range o.opened {
		if e.opts.Context != want[e.dir] {
			t.Fatalf("%s opened with context %d", e.dir, e.opts.Context)
		}
	}

	// One model fits: "fixed" evicted "auto".
	for _, s := range m.Statuses() {
		if s.State == StateReady && s.Context != 8192 {
			t.Fatalf("%s reports context %d", s.Model, s.Context)
		}
	}
}

func TestMemoryBudgetEvictsOnlyWhatIsNeeded(t *testing.T) {
	o := &fakeOpener{}
	m := NewManager(o.open)
	defer m.Close(t.Context())
	m.Sync(10<<30, []Config{
		{Model: "a", MemoryBytes: 2 << 30}, {Model: "b", MemoryBytes: 3 << 30},
		{Model: "c", MemoryBytes: 5 << 30}, {Model: "d", MemoryBytes: 7 << 30},
		{Model: "huge", MemoryBytes: 12 << 30}, {Model: "unknown"},
	})
	load := func(id string) {
		t.Helper()
		if _, err := complete(t, m, id); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"a", "b", "c", "b"} {
		load(id)
	}
	if o.count() != 3 || state(m, "a") != StateReady || state(m, "c") != StateReady {
		t.Fatal("three models should fit in exactly 10 GiB")
	}
	if s := m.Statuses()[2]; s.MemoryBytes != 5<<30 {
		t.Fatalf("reported estimate %d", s.MemoryBytes)
	}
	// a and c are oldest. Together they free exactly enough for d.
	load("d")
	if state(m, "a") != StateUnloaded || state(m, "c") != StateUnloaded || state(m, "b") != StateReady || state(m, "d") != StateReady {
		t.Fatalf("wrong models retained: %+v", m.Statuses())
	}
	for _, id := range []string{"huge", "unknown"} {
		load(id)
		for _, s := range m.Statuses() {
			if (s.State == StateReady) != (s.Model == id) {
				t.Fatalf("%s should run alone: %+v", id, s)
			}
		}
		load("a")
		if state(m, id) != StateUnloaded {
			t.Fatalf("%s should release the full budget", id)
		}
	}
}

func TestBudgetReductionProtectsActiveRequests(t *testing.T) {
	m := NewManager((&fakeOpener{}).open)
	defer m.Close(t.Context())
	configs := []Config{{Model: "a", MemoryBytes: 4 << 30}, {Model: "b", MemoryBytes: 5 << 30}, {Model: "c", MemoryBytes: 1 << 30}}
	m.Sync(10<<30, configs)
	a, _ := m.Model("a")
	b, _ := m.Model("b")
	if err := a.acquire(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := b.acquire(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := complete(t, m, "c"); err != nil {
		t.Fatal(err)
	}
	m.Sync(6<<30, configs)
	waitFor(t, "idle model evicted on budget change", func() bool { return state(m, "c") == StateUnloaded })
	if state(m, "a") != StateReady || state(m, "b") != StateReady {
		t.Fatal("busy engines evicted")
	}
	b.release()
	waitFor(t, "b released after request", func() bool { return state(m, "b") == StateUnloaded })
	a.release()
	if state(m, "a") != StateReady {
		t.Fatal("a still fits")
	}
}

type delayedCloseEngine struct {
	fakeEngine
	closeStarted chan struct{}
	finishClose  chan struct{}
}

func (e *delayedCloseEngine) Close() {
	close(e.closeStarted)
	<-e.finishClose
}

func TestMemoryReservedUntilEngineCloses(t *testing.T) {
	open := make(chan struct{})
	e := &delayedCloseEngine{closeStarted: make(chan struct{}), finishClose: make(chan struct{})}
	m := NewManager(func(string, engine.Options) (Engine, error) {
		<-open
		return e, nil
	})
	defer m.Close(t.Context())
	unblockOpen := sync.OnceFunc(func() { close(open) })
	unblockClose := sync.OnceFunc(func() { close(e.finishClose) })
	defer unblockClose()
	defer unblockOpen()

	m.Sync(10<<30, []Config{{Model: "a", MemoryBytes: 7 << 30}})
	if err := m.Load("a"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "engine to start loading", func() bool { return state(m, "a") == StateLoading })
	checkRoom := func() {
		t.Helper()
		m.mu.Lock()
		defer m.mu.Unlock()
		if !m.makeRoomLocked(3<<30) || m.makeRoomLocked(4<<30) {
			t.Fatal("expected exactly 3 GiB available")
		}
	}
	checkRoom()
	// Removing an engine during load must keep its reservation until Close returns.
	m.Sync(10<<30, nil)
	checkRoom()
	unblockOpen()
	select {
	case <-e.closeStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("removed engine was not closed")
	}
	checkRoom()
	unblockClose()
	waitFor(t, "memory released", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.makeRoomLocked(10 << 30)
	})
}

func TestReserveRemoval(t *testing.T) {
	opener := &fakeOpener{}
	m := NewManager(opener.open)
	defer m.Close(t.Context())
	m.Sync(100, []Config{
		{Model: "custom", Path: "/model", Options: engine.Options{DFlash2: "/assistant"}, MemoryBytes: 10},
		{Model: "other", Path: "/other", MemoryBytes: 10},
	})
	lm, _ := m.Model("custom")
	if err := lm.acquire(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/model", "/assistant"} {
		if _, err := m.ReserveRemoval(t.Context(), path); err == nil {
			lm.release()
			t.Fatalf("reserved %q while serving a request", path)
		}
	}
	lm.release()
	done, err := m.ReserveRemoval(t.Context(), "/assistant/")
	if err != nil {
		t.Fatal(err)
	}
	if !opener.opened[0].closed.Load() || state(m, "custom") != StateUnloaded {
		t.Fatal("idle model not released before moving its assistant")
	}
	if _, err := complete(t, m, "custom"); !errors.Is(err, ErrRemoved) {
		t.Fatalf("started a request during removal: %v", err)
	}
	if _, err := complete(t, m, "other"); err != nil {
		t.Fatalf("unrelated model: %v", err)
	}
	done()
	if _, err := complete(t, m, "custom"); err != nil {
		t.Fatalf("failed removal left the model unavailable: %v", err)
	}
}

func TestCalibrationReservation(t *testing.T) {
	open := &fakeOpener{}
	m := NewManager(open.open)
	defer m.Close(context.Background())
	m.Sync(100, []Config{{Model: "held", Path: "source", MemoryBytes: 60}})
	if _, err := complete(t, m, "held"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	release, err := m.ReserveCalibration(ctx, 75)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if state(m, "held") != StateUnloaded {
		t.Fatal("did not release idle model before calibration")
	}
	lm, _ := m.Model("held")
	until, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	if err := lm.acquire(until); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("load during calibration: %v", err)
	}
	release()
	if err := lm.acquire(ctx); err != nil {
		t.Fatal(err)
	}
	defer lm.release()
	wait, cancelWait := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancelWait()
	if _, err := m.ReserveCalibration(wait, 75); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("calibration interrupted an active model: %v", err)
	}
	if open.count() != 2 {
		t.Fatalf("unexpected loads %d", open.count())
	}
}
