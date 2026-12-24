// Package app wires the settings, gateway, local models and UI backend
// together for the desktop app and the headless daemon.
package app

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/adrianliechti/wingman-companion/pkg/activity"
	"github.com/adrianliechti/wingman-companion/pkg/download"
	"github.com/adrianliechti/wingman-companion/pkg/gateway"
	"github.com/adrianliechti/wingman-companion/pkg/local"
	"github.com/adrianliechti/wingman-companion/pkg/server"
	"github.com/adrianliechti/wingman-companion/pkg/settings"
)

type Options struct {
	// SettingsPath defaults to the user configuration directory.
	SettingsPath string

	// ModelsDir defaults to settings.ModelsDir().
	ModelsDir string

	UI fs.FS

	// ShowWindow, NewWindow and Quit control the desktop windows; nil
	// without them.
	ShowWindow func(params map[string]string) error
	NewWindow  func(params map[string]string) error
	Quit       func()
}

type App struct {
	Settings  *settings.Store
	Activity  *activity.Hub
	Locals    *local.Manager
	Gateway   *gateway.Gateway
	Models    *local.Scanner
	Downloads *download.Manager

	// UI is the desktop UI's backend and assets.
	UI *server.Server

	mu       sync.Mutex
	scanned  string // fingerprint of the last applied scan
	stop     context.CancelFunc
	watching sync.WaitGroup
}

// Start loads the settings and starts the gateway. A gateway that cannot
// start (for example a port in use) is reported in its status instead.
func Start(opts Options) (*App, error) {
	path := opts.SettingsPath
	if path == "" {
		p, err := settings.DefaultPath()
		if err != nil {
			return nil, err
		}
		path = p
	}

	store, err := settings.Open(path)
	if err != nil {
		return nil, err
	}

	modelsDir := opts.ModelsDir
	if modelsDir == "" {
		modelsDir = settings.ModelsDir()
	}

	// Daily usage lives next to the settings, in $WINGMAN_HOME/usage.json.
	usage, err := activity.OpenUsage(filepath.Join(filepath.Dir(path), "usage.json"))
	if err != nil {
		return nil, err
	}

	ctx, stop := context.WithCancel(context.Background())
	a := &App{
		Settings: store,
		Activity: activity.New(500),
		Locals:   local.NewManager(nil),
		Models:   local.NewScanner(modelsDir),
		stop:     stop,
	}
	a.Activity.Usage = usage

	a.Gateway = gateway.New(a.Activity, a.Locals)
	a.Downloads = download.New(modelsDir, a.rescan)

	if err := a.Apply(store.Get()); err != nil {
		slog.Error("gateway configuration", "error", err)
	}

	a.UI = server.New(server.Options{
		Settings:   store,
		Gateway:    a.Gateway,
		Locals:     a.Locals,
		Activity:   a.Activity,
		Models:     a.Models,
		Downloads:  a.Downloads,
		Apply:      a.Apply,
		UI:         opts.UI,
		ShowWindow: opts.ShowWindow,
		NewWindow:  opts.NewWindow,
		Quit:       opts.Quit,
	})

	a.watching.Go(func() { a.watch(ctx) })
	a.watching.Go(func() { a.UI.RefreshCatalogs(ctx) })

	return a, nil
}

// Apply serves the settings plus the models found in the models directory.
func (a *App) Apply(s settings.Settings) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.apply(s, a.Models.Scan())
}

func (a *App) apply(s settings.Settings, found []local.Found) error {
	a.scanned = fingerprint(found)
	s, _ = a.Models.Configured(s, found)
	return a.Gateway.ApplyWithDiscovered(s, found)
}

func (a *App) rescan() {
	a.mu.Lock()
	defer a.mu.Unlock()

	found := a.Models.Scan()
	if fingerprint(found) != a.scanned {
		slog.Info("models folder changed", "dir", a.Models.Dir)
		if err := a.apply(a.Settings.Get(), found); err != nil {
			slog.Error("gateway configuration", "error", err)
		}
	}
}

// watch picks up model folders that are added, removed or finish copying.
func (a *App) watch(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		a.rescan()
	}
}

func fingerprint(found []local.Found) string {
	var b strings.Builder
	for _, f := range found {
		fmt.Fprintf(&b, "%s|%s|%s|%s|%t|%s|%t|%t|%t|%t|%t|%s|%s\n", f.Path, f.LinkTarget, f.SuggestedModel, f.WeightLayout(),
			f.Supported, f.Architecture, f.Vision, f.ImageGeneration, f.SpeechGeneration, f.Transcription, f.Watermark, f.Assistant, f.Error)
	}
	return b.String()
}

// Close stops serving and unloads the local models.
func (a *App) Close() {
	a.stop()
	a.UI.Close()
	a.Downloads.Close()
	a.watching.Wait()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	a.Gateway.Close(ctx)
	a.Locals.Close(ctx)
	a.Activity.Usage.Close()
}
