package main

import (
	_ "embed"
	"log"
	"os"

	companion "github.com/adrianliechti/wingman-companion"
	"github.com/adrianliechti/wingman-companion/pkg/app"

	shell "github.com/adrianliechti/go-shell"
)

// trayIcon is the menu bar glyph, black on transparent: macOS tints it.
//
//go:embed trayicon.png
var trayIcon []byte

func main() {
	a, err := app.Start(app.Options{
		UI:         companion.DistFS,
		ShowWindow: shell.ShowWindow,
		// Chats open independently. ShowWindow should only find Settings.
		NewWindow: func(params map[string]string) error {
			return shell.OpenWindow(shell.WindowOptions{Params: params, Auxiliary: true})
		},
		Quit: shell.Quit,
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

		// Capture starts only when the user presses the microphone in Chat.
		Microphone: true,

		// Start in the menu bar; the popover, or opening the app again,
		// shows the window.
		Hidden: true,

		// Use the compact macOS toolbar and let go-shell position its controls.
		TitleBar: shell.TitleBarOptions{
			Overlay: true,
			Height:  40,
		},

		FileMenu: []shell.MenuItem{
			{Title: "Settings…", Command: "settings", Key: ","},
			{Separator: true},
			{Title: "General", Command: "general", Key: "1"},
			{Title: "Models", Command: "models", Key: "2"},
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
