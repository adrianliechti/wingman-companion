package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/adrianliechti/wingman-companion/pkg/settings"
)

// Keep removing files separate from pausing a transfer. In particular, a
// late pause request must never remove a download that just finished.
func (s *Server) handleRemoveDownload(w http.ResponseWriter, r *http.Request) {
	d := s.opts.Downloads
	if d == nil {
		http.NotFound(w, r)
		return
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if s.packages.active() {
		writeError(w, http.StatusConflict, errors.New("wait for the package operation to finish"))
		return
	}
	id := r.PathValue("model")
	dir, err := d.InstalledPath(id)
	if err == nil {
		err = s.removeDownload(r.Context(), dir, func() error { return d.Remove(id, s.opts.Trash) })
	}
	writeDownloads(w, d, err)
}

func (s *Server) removeDownload(ctx context.Context, dir string, move func() error) error {
	release, err := s.opts.Locals.ReserveRemoval(ctx, dir)
	if err != nil {
		return err
	}
	defer release()

	// Remove only overrides for this checkpoint. If an assistant is removed,
	// its base model keeps the rest of its settings.
	next := s.opts.Settings.Get()
	changed := false
	next.Providers = slices.DeleteFunc(next.Providers, func(p settings.Provider) bool {
		if p.Type != settings.TypeLocal || p.Local == nil {
			return false
		}
		if filepath.Clean(p.Local.Path) == dir {
			changed = true
			return true
		}
		if p.Local.Assistant != "" && filepath.Clean(p.Local.Assistant) == dir {
			changed = true
			p.Local.Assistant = ""
		}
		return false
	})
	if changed {
		if err := next.Validate(); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := move(); err != nil {
		return fmt.Errorf("could not move %s to Trash: %w", filepath.Base(dir), err)
	}

	// Even if saving the optional override fails, stop serving removed files.
	var saveErr error
	if changed {
		_, saveErr = s.opts.Settings.Save(next)
	}
	if err := errors.Join(saveErr, s.opts.Apply(next)); err != nil {
		return fmt.Errorf("moved %s to Trash, but could not update Wingman: %w", filepath.Base(dir), err)
	}
	return nil
}

// Only use the platform trash operation. If it fails, leave the files alone.
func moveToTrash(dir string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("/usr/bin/trash", abs)
	case "windows":
		// Pass the path as data, never as PowerShell source. Let the shell
		// show its own warning if the folder is too big for the Recycle Bin.
		const script = `$ErrorActionPreference='Stop'
Add-Type -AssemblyName Microsoft.VisualBasic
[Microsoft.VisualBasic.FileIO.FileSystem]::DeleteDirectory($env:WINGMAN_TRASH_DIR, 'AllDialogs', 'SendToRecycleBin', 'ThrowException')`
		cmd = exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
		cmd.Env = append(os.Environ(), "WINGMAN_TRASH_DIR="+abs)
	default:
		cmd = exec.Command("gio", "trash", abs)
	}
	if err := cmd.Run(); err != nil {
		return err
	}
	if _, err := os.Lstat(abs); !errors.Is(err, os.ErrNotExist) {
		return errors.New("the folder is still present")
	}
	return nil
}
