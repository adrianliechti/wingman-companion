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

	m.Sync(1, []Config{{Model: "a", Path: "/a"}})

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

	m.Sync(1, []Config{{Model: "a", Path: "/a"}})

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

	m.Sync(1, []Config{{Model: "a", Path: "/a", IdleTimeout: time.Minute}})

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

	m.Sync(1, []Config{{Model: "a", Path: "/a"}, {Model: "b", Path: "/b"}})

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

	m.Sync(1, []Config{{Model: "a", Path: "/a"}, {Model: "b", Path: "/b"}})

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

	m.Sync(1, []Config{{Model: "a", Path: "/a"}})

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

	m.Sync(2, []Config{{Model: "a", Path: "/a"}, {Model: "b", Path: "/b"}})

	if _, err := complete(t, m, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := complete(t, m, "b"); err != nil {
		t.Fatal(err)
	}

	// a keeps its engine with a new idle timeout; b is removed.
	m.Sync(2, []Config{{Model: "a", Path: "/a", IdleTimeout: time.Hour}})

	if got := state(m, "a"); got != StateReady {
		t.Fatalf("a = %s", got)
	}
	waitFor(t, "b closed", func() bool { return o.opened[1].closed.Load() })

	// Changing the engine options reloads.
	m.Sync(2, []Config{{Model: "a", Path: "/a", Options: engine.Options{KVBits: 8}}})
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

	m.Sync(1, []Config{{Model: "a", Path: "/a"}})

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

func TestRendererSharesResidentLimitAndReleasesOnCancel(t *testing.T) {
	o := &fakeOpener{}
	m := NewManager(o.open)
	ctx, cancel := context.WithCancel(t.Context())
	defer m.Close(t.Context())
	defer cancel()
	m.Sync(1, []Config{{Model: "chat"}, {Model: "paint", ImageGeneration: true}})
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
		t.Fatal("renderer did not take the chat model's slot")
	}
	if m.Statuses()[1].Active != 1 || !errors.Is(m.Unload("paint"), ErrBusy) {
		t.Fatal("generation should hold the slot until it finishes")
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

	m.Sync(2, []Config{{Model: "a", Path: "/a"}, {Model: "b", Path: "/b"}})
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
	m.Sync(1, []Config{
		{Model: "auto", Path: "/a", AutoContext: func() int { calls++; return 65536 }},
		{Model: "fixed", Path: "/b", Options: engine.Options{Context: 8192}, AutoContext: func() int { return 1 }},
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
