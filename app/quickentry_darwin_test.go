//go:build darwin && cgo

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMacSelection(t *testing.T) {
	// Exercise the process and file boundary without requesting screen access.
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	picker := filepath.Join(dir, "screencapture")
	for _, tc := range []struct {
		name, script, want string
		fails              bool
	}{
		{"escape", "exit 1", "", false},
		{"selection", `printf pixels > "$6"`, "pixels", false},
		{"failure", `echo denied >&2; exit 1`, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := "#!/bin/sh\n" + `[ "$1 $2 $3 $4 $5" = "-i -s -x -t png" ] || { echo bad-flags; exit 1; }` + "\n" + tc.script
			if err := os.WriteFile(picker, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			got, err := selectRegion(t.Context(), picker)
			if (err != nil) != tc.fails || string(got) != tc.want {
				t.Fatalf("selection: %q %v", got, err)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 1 || files[0].Name() != "screencapture" {
				t.Fatalf("temporary capture left on disk: %v %v", files, err)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := selectRegion(ctx, picker); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled request: %v", err)
	}
}
