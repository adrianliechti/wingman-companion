package main

import (
	_ "embed"
	"log"
	"os"

	desktop "github.com/adrianliechti/wingman-desktop"
	"github.com/adrianliechti/wingman-desktop/pkg/app"

	shell "github.com/adrianliechti/go-shell"
)

// trayIcon is the menu bar glyph, black on transparent: macOS tints it.
//
//go:embed trayicon.png
var trayIcon []byte

func main() {
	a, err := app.Start(app.Options{
		UI:         desktop.DistFS,
		PickFolder: shell.PickFolder,
		ShowWindow: shell.ShowWindow,
		NewWindow:  shell.NewWindow,
		Quit:       shell.Quit,
	})

	if err != nil {
		log.Fatal(err)
	}

	err = shell.Run(shell.Options{
		Title:   "Wingman",
		Handler: a.UI,

		Width:  760,
		Height: 540,

		MinWidth:  640,
		MinHeight: 420,

		// Start in the menu bar; the popover, or opening the app again,
		// shows the window.
		Hidden: true,

		// The page draws under the title bar: the macOS traffic lights sit in
		// the sidebar's top row, centered in its 48px toolbar height.
		TitleBar: shell.TitleBarOptions{
			Overlay:         true,
			ControlsOffsetX: 8,
			ControlsOffsetY: 8,

			Height: 48,
		},

		FileMenu: []shell.MenuItem{
			{Title: "General", Command: "general", Key: "1"},
			{Title: "Models", Command: "models", Key: "2"},
			{Title: "Activity", Command: "activity", Key: "3"},
			{Separator: true},
		},

		// Wingman keeps serving with its windows closed, from the menu bar
		// (the notification area on Windows). The popover is the UI page
		// with ?tray; it fits its content up to Height.
		Tray: &shell.TrayOptions{
			Icon:    trayIcon,
			Tooltip: "Wingman",
			Params:  map[string]string{"tray": "1"},
			Width:   340,
			Height:  560,
		},

		OnShutdown: a.Close,

		Debug: os.Getenv("WINGMAN_DEBUG") != "",
	})

	if err != nil {
		log.Fatal(err)
	}
}
