// Package server is the desktop UI's backend: settings, provider catalogs,
// local model control and a live event stream of the gateway's activity.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/adrianliechti/wingman-companion/pkg/activity"
	"github.com/adrianliechti/wingman-companion/pkg/catalog"
	"github.com/adrianliechti/wingman-companion/pkg/download"
	"github.com/adrianliechti/wingman-companion/pkg/gateway"
	"github.com/adrianliechti/wingman-companion/pkg/local"
	"github.com/adrianliechti/wingman-companion/pkg/settings"
)

type Options struct {
	Settings  *settings.Store
	Gateway   *gateway.Gateway
	Locals    *local.Manager
	Activity  *activity.Hub
	Models    *local.Scanner
	Downloads *download.Manager

	// Apply serves saved settings together with the models directory.
	Apply func(settings.Settings) error

	// UI holds the built web assets.
	UI fs.FS

	// Trash moves a verified download to the system Trash.
	Trash func(path string) error

	// ShowWindow brings the app's window to the front, or opens one with
	// params; NewWindow always opens another; Quit ends the app. All are nil
	// without a window (wingmand).
	ShowWindow func(params map[string]string) error
	NewWindow  func(params map[string]string) error
	Quit       func()
}

type Server struct {
	opts Options
	mux  *http.ServeMux

	// Serialize settings writes and gateway swaps with background refreshes.
	settingsMu sync.Mutex
	packages   packageJobs

	// navigation tells open pages which view to show.
	navMu sync.Mutex
	navs  map[chan string]struct{}
}

func New(opts Options) *Server {
	if opts.Trash == nil {
		opts.Trash = moveToTrash
	}
	s := &Server{opts: opts, mux: http.NewServeMux(), navs: map[chan string]struct{}{}}

	s.mux.HandleFunc("GET /api/info", s.handleInfo)
	s.mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	s.mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
	s.mux.HandleFunc("GET /api/preferences", s.handlePreferences)
	s.mux.HandleFunc("PATCH /api/preferences", s.handlePreferences)
	s.mux.HandleFunc("POST /api/catalog", s.handleCatalog)
	s.mux.HandleFunc("POST /api/local/inspect", s.handleInspect)
	s.mux.HandleFunc("GET /api/local/discovered", s.handleDiscovered)
	s.mux.HandleFunc("POST /api/local/rescan", s.handleRescan)
	s.mux.HandleFunc("POST /api/local/package/preview", s.handlePackagePreview)
	s.mux.HandleFunc("POST /api/local/package", s.handlePackageStart)
	s.mux.HandleFunc("GET /api/local/package", s.handlePackageStatus)
	s.mux.HandleFunc("DELETE /api/local/package/{id}", s.handlePackageCancel)
	s.mux.HandleFunc("GET /api/local/downloads", s.handleDownloads)
	s.mux.HandleFunc("POST /api/local/downloads/{model}", s.handleDownloads)
	s.mux.HandleFunc("DELETE /api/local/downloads/{model}", s.handleDownloads)
	s.mux.HandleFunc("DELETE /api/local/downloads/{model}/files", s.handleRemoveDownload)
	s.mux.HandleFunc("POST /api/local/models/{model}/load", s.handleLoad)
	s.mux.HandleFunc("POST /api/local/models/{model}/unload", s.handleUnload)
	s.mux.HandleFunc("GET /api/activity", s.handleActivity)
	s.mux.HandleFunc("DELETE /api/activity", s.handleClearActivity)
	s.mux.HandleFunc("GET /api/events", s.handleEvents)
	s.mux.HandleFunc("GET /api/usage", s.handleUsage)
	s.mux.HandleFunc("POST /api/window", s.handleWindow)
	s.mux.HandleFunc("POST /api/quit", s.handleQuit)
	s.mux.Handle("/api/gateway/", http.StripPrefix("/api/gateway", http.HandlerFunc(s.handleGateway)))

	if opts.UI != nil {
		// Unknown API routes should not fall through to the app's index page.
		s.mux.Handle("/api/", http.NotFoundHandler())
		s.mux.Handle("/", spa(opts.UI))
	}

	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"settings_path": s.opts.Settings.Path(),
		"models_dir":    s.opts.Models.Dir,
		"memory":        local.SystemMemory(s.opts.Settings.Get().Engine.MemoryPercent()),
		"backend":       local.DefaultBackend(),
		"gpu":           local.SystemGPU(),
	})
}

// providerView hides stored API keys from the page.
type providerView struct {
	settings.Provider
	Models        []string `json:"models,omitempty"`
	TokenHint     string   `json:"token_hint,omitempty"`
	RefreshModels bool     `json:"refresh_models,omitempty"`
}

type settingsView struct {
	Server    settings.Server `json:"server"`
	Engine    settings.Engine `json:"engine"`
	Providers []providerView  `json:"providers"`
}

func view(st settings.Settings) settingsView {
	v := settingsView{Server: st.Server, Engine: st.Engine, Providers: []providerView{}}
	for _, p := range st.Providers {
		pv := providerView{Provider: p, Models: p.Models}
		if p.Token != "" {
			pv.TokenHint = hint(p.Token)
			pv.Token = ""
		}
		v.Providers = append(v.Providers, pv)
	}
	return v
}

func hint(token string) string {
	if len(token) <= 8 {
		return "••••"
	}
	return "••••" + token[len(token)-4:]
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, view(s.opts.Settings.Get()))
}

func (s *Server) handlePreferences(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var prefs settings.Preferences
	var err error
	if r.Method == http.MethodPatch {
		patch, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<10))
		if readErr != nil {
			writeError(w, http.StatusBadRequest, settings.ErrInvalidPreferences)
			return
		}
		prefs, err = s.opts.Settings.PatchPreferences(patch)
	} else {
		prefs, err = s.opts.Settings.Preferences()
	}
	if errors.Is(err, settings.ErrInvalidPreferences) {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("Could not access UI preferences."))
		return
	}
	writeJSON(w, prefs)
}

// RefreshCatalogs updates enabled accounts independently. Never log
// provider error bodies, which may contain key details.
func (s *Server) RefreshCatalogs(ctx context.Context) {
	var workers sync.WaitGroup
	for _, p := range s.opts.Settings.Get().Providers {
		if p.Disabled || !p.Type.Remote() || p.Token == "" {
			continue
		}
		workers.Go(func() {
			ids, err := catalog.IDs(ctx, p)
			if ctx.Err() != nil {
				return
			}
			if err != nil || len(ids) == 0 {
				slog.Warn("keeping cached models after catalog lookup failed", "provider", p.Label())
				return
			}
			s.updateModels(ctx, p, ids)
		})
	}
	workers.Wait()
}

func (s *Server) updateModels(ctx context.Context, previous settings.Provider, ids []string) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()

	if ctx.Err() != nil {
		return
	}
	saved, changed, err := s.opts.Settings.UpdateModels(previous, ids)
	if changed {
		err = s.opts.Apply(saved)
	}
	if err != nil {
		slog.Warn("refreshing models", "provider", previous.Label(), "error", err)
	}
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsView
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	current := s.opts.Settings.Get()

	next := settings.Settings{Server: in.Server, Engine: in.Engine}
	var refresh []int
	for i, pv := range in.Providers {
		p := pv.Provider
		if p.Type.Remote() {
			// Model IDs belong to the catalog, never to the settings form.
			old, ok := current.Provider(p.ID)
			same := ok && old.Type == p.Type
			if same && p.Token == "" {
				p.Token = old.Token
			}
			p.Models = nil
			keep := same && p.Token == old.Token && !pv.RefreshModels
			if keep {
				p.Models = old.Models
			}
			if !keep || (old.Disabled && !p.Disabled) {
				refresh = append(refresh, i)
			}
		}
		next.Providers = append(next.Providers, p)
	}

	next.Normalize()
	if err := next.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	for _, i := range refresh {
		p := &next.Providers[i]
		models, err := catalog.IDs(r.Context(), *p)
		// Re-enabling an unchanged key can use the same offline fallback
		// as startup. Explicit refreshes and new keys must succeed.
		if (err != nil || len(models) == 0) && len(p.Models) > 0 {
			continue
		}
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		if len(models) == 0 {
			writeError(w, http.StatusUnprocessableEntity, fmt.Errorf("%s has no supported stable models for this API key", p.Label()))
			return
		}
		p.Models = models
	}

	saved, err := s.opts.Settings.Save(next)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	if err := s.opts.Apply(saved); err != nil {
		// Saved, but the gateway keeps its previous configuration.
		slog.Error("apply settings", "error", err)
		writeError(w, http.StatusUnprocessableEntity, err)
		return
	}

	writeJSON(w, view(saved))
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Type       settings.ProviderType `json:"type"`
		Token      string                `json:"token"`
		ProviderID string                `json:"provider_id"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	token := strings.TrimSpace(in.Token)
	if token == "" && in.ProviderID != "" {
		if p, ok := s.opts.Settings.Get().Provider(in.ProviderID); ok && p.Type == in.Type {
			token = p.Token
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	models, err := catalog.List(ctx, in.Type, token)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}

	writeJSON(w, map[string]any{"models": models})
}

func (s *Server) handleInspect(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	result, err := local.Inspect(settings.ExpandHome(in.Path))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	writeJSON(w, result)
}

// discovered is a model folder in the models directory.
type discovered struct {
	local.Found

	// Provider is the settings entry for the folder, if customized.
	Provider string `json:"provider,omitempty"`

	// Served reports whether the gateway serves the folder with defaults.
	Served bool `json:"served"`

	Defaults settings.Local `json:"defaults"`
}

func (s *Server) discovered() map[string]any {
	found := s.opts.Models.Scan()
	current, external := s.opts.Models.Configured(s.opts.Settings.Get(), found)
	effective := local.WithDiscovered(current, found)
	budget := local.SystemMemory(current.Engine.MemoryPercent()).Budget

	models := []discovered{}

	for _, f := range found {
		d := discovered{Found: f, Defaults: local.DefaultLocal(f, budget)}

		for _, p := range current.Providers {
			if p.Type == settings.TypeLocal && p.Local != nil && filepath.Clean(p.Local.Path) == filepath.Clean(f.Path) {
				d.Provider = p.ID
			}
		}

		_, d.Served = effective.Provider(local.AutoID(f.Name))
		models = append(models, d)
	}

	return map[string]any{
		"dir": s.opts.Models.Dir, "models": models, "external": external,
		"free_bytes": freeSpace(s.opts.Models.Dir),
	}
}

func (s *Server) handleDiscovered(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.discovered())
}

func (s *Server) handleRescan(w http.ResponseWriter, r *http.Request) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if err := s.opts.Apply(s.opts.Settings.Get()); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err)
		return
	}
	writeJSON(w, s.discovered())
}

func (s *Server) handleDownloads(w http.ResponseWriter, r *http.Request) {
	d := s.opts.Downloads
	if d == nil {
		http.NotFound(w, r)
		return
	}
	var err error
	switch r.Method {
	case http.MethodPost:
		s.settingsMu.Lock()
		if s.packages.active() {
			err = errors.New("wait for the package operation to finish")
		} else {
			err = d.Start(r.PathValue("model"))
		}
		s.settingsMu.Unlock()
	case http.MethodDelete:
		err = d.Pause(r.PathValue("model"))
	}
	writeDownloads(w, d, err)
}

func writeDownloads(w http.ResponseWriter, d *download.Manager, err error) {
	if err != nil {
		status := http.StatusConflict
		if errors.Is(err, download.ErrUnknown) {
			status = http.StatusNotFound
		}
		writeError(w, status, err)
		return
	}
	writeJSON(w, d.List())
}

func (s *Server) handleLoad(w http.ResponseWriter, r *http.Request) {
	if err := s.opts.Locals.Load(r.PathValue("model")); err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleUnload(w http.ResponseWriter, r *http.Request) {
	if err := s.opts.Locals.Unload(r.PathValue("model")); err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func statusFor(err error) int {
	switch {
	case errors.Is(err, local.ErrUnknown):
		return http.StatusNotFound
	case errors.Is(err, local.ErrBusy):
		return http.StatusConflict
	case errors.Is(err, local.ErrNoPreload):
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"records": s.opts.Activity.Recent(),
		"totals":  s.opts.Activity.Totals(),
	})
}

func (s *Server) handleClearActivity(w http.ResponseWriter, r *http.Request) {
	s.opts.Activity.Clear()
	w.WriteHeader(http.StatusNoContent)
}

// handleUsage returns the usage of the last ?days=N days (default today).
func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	writeJSON(w, s.opts.Activity.Usage.Since(min(max(days, 1), activity.UsageDays)))
}

// Each chat opens separately. The other views share a Settings
// window, which gets the requested view by URL on open or by event on reuse.
func (s *Server) handleWindow(w http.ResponseWriter, r *http.Request) {
	var req struct {
		View string `json:"view"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	switch req.View {
	case "activity": // Older links open the same content in General.
		req.View = "general"
	case "general", "models", "desktop", "chat":
	default:
		writeError(w, http.StatusBadRequest, errors.New("unknown view"))
		return
	}
	if s.opts.ShowWindow == nil || s.opts.NewWindow == nil {
		writeError(w, http.StatusNotImplemented, errors.New("no window"))
		return
	}

	show := s.opts.ShowWindow
	if req.View == "chat" {
		show = s.opts.NewWindow
	} else {
		s.navigate(req.View)
	}
	if err := show(map[string]string{"view": req.View}); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleGateway gives the page's chat the API under /api/gateway/v1/...
func (s *Server) handleGateway(w http.ResponseWriter, r *http.Request) {
	s.opts.Gateway.ServeApp(w, r)
}

func (s *Server) handleQuit(w http.ResponseWriter, r *http.Request) {
	if s.opts.Quit == nil {
		writeError(w, http.StatusNotImplemented, errors.New("no window"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
	s.opts.Quit()
}

func (s *Server) navigate(view string) {
	s.navMu.Lock()
	defer s.navMu.Unlock()
	for ch := range s.navs {
		select {
		case ch <- view:
		default:
		}
	}
}

func (s *Server) subscribeNavigation() (<-chan string, func()) {
	ch := make(chan string, 1)
	s.navMu.Lock()
	s.navs[ch] = struct{}{}
	s.navMu.Unlock()
	return ch, func() {
		s.navMu.Lock()
		delete(s.navs, ch)
		s.navMu.Unlock()
	}
}

// handleEvents streams "status", "models", "record", "usage" and "navigate"
// server-sent events.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, errors.New("streaming unsupported"))
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")

	records, unsubscribe := s.opts.Activity.Subscribe()
	defer unsubscribe()

	navigation, stopNavigation := s.subscribeNavigation()
	defer stopNavigation()

	send := func(event string, v any) bool {
		data, err := json.Marshal(v)
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	// Take each change channel before its snapshot so no update is lost.
	gatewayChanged := s.opts.Gateway.Changed()
	send("status", s.opts.Gateway.Status())

	modelsChanged := s.opts.Locals.Changed()
	send("models", s.opts.Locals.Statuses())

	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()

	for {
		var ok bool

		select {
		case <-r.Context().Done():
			return

		case <-gatewayChanged:
			gatewayChanged = s.opts.Gateway.Changed()
			ok = send("status", s.opts.Gateway.Status())

		case <-modelsChanged:
			modelsChanged = s.opts.Locals.Changed()
			ok = send("models", s.opts.Locals.Statuses())

		case rec := <-records:
			ok = send("record", map[string]any{"record": rec, "totals": s.opts.Activity.Totals()})
			if ok && rec.State != activity.StateRunning {
				ok = send("usage", s.opts.Activity.Usage.Since(1))
			}

		case view := <-navigation:
			ok = send("navigate", view)

		case <-ping.C:
			_, err := fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
			ok = err == nil
		}

		if !ok {
			return
		}
	}
}

// spa serves the built UI, answering unknown paths with index.html.
func spa(ui fs.FS) http.Handler {
	files := http.FileServerFS(ui)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}

		if _, err := fs.Stat(ui, name); err != nil {
			r = r.Clone(r.Context())
			r.URL.Path = "/"
		}

		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}

		files.ServeHTTP(w, r)
	})
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	return dec.Decode(v)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}
