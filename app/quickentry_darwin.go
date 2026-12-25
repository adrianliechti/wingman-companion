//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework CoreGraphics
#import <AppKit/AppKit.h>
#include <CoreGraphics/CoreGraphics.h>

// This window follows the user across Spaces, including full-screen apps.
// Check membership on the main thread in case the app is already quitting.
static void configurePrompt(uintptr_t handle) {
	dispatch_sync(dispatch_get_main_queue(), ^{
		for (NSWindow *window in NSApp.windows) {
			if ((uintptr_t)(__bridge void *)window != handle) continue;
			window.collectionBehavior |= NSWindowCollectionBehaviorCanJoinAllSpaces
				| NSWindowCollectionBehaviorFullScreenAuxiliary;
			if (@available(macOS 13.0, *)) {
				window.collectionBehavior |= NSWindowCollectionBehaviorCanJoinAllApplications;
			}
			break;
		}
	});
}
*/
import "C"

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

func configurePrompt(handle uintptr) {
	C.configurePrompt(C.uintptr_t(handle))
}

// Ask only on an explicit selection. Without permission, screencapture can
// produce just the wallpaper instead of the windows the user selected.
func captureRegion(ctx context.Context) ([]byte, error) {
	if !C.CGPreflightScreenCaptureAccess() && !C.CGRequestScreenCaptureAccess() {
		return nil, errors.New("Allow Wingman in System Settings → Privacy & Security → Screen & System Audio Recording, then reopen Wingman.")
	}
	return selectRegion(ctx, "/usr/sbin/screencapture")
}

func selectRegion(ctx context.Context, executable string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "wingman-capture-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	// Give the system rectangle picker a private destination. Escape leaves
	// no output file and can return a nonzero exit code.
	path := filepath.Join(dir, "selection.png")
	cmd := exec.CommandContext(ctx, executable, "-i", "-s", "-x", "-t", "png", path)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil && (cmd.ProcessState == nil || !cmd.ProcessState.Exited() || len(output) != 0) {
		return nil, errors.New("Could not capture the selection. Check screen recording access for Wingman.")
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, maxCapture+1))
}
