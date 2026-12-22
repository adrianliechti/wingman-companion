// Command wingmand runs the gateway without a window, using the desktop
// app's settings. With -ui it also serves the settings UI, unauthenticated,
// which is meant for UI development with `npm run dev`.
package main

import (
	"context"
	"flag"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	companion "github.com/adrianliechti/wingman-companion"
	"github.com/adrianliechti/wingman-companion/pkg/app"
	"github.com/adrianliechti/wingman-companion/pkg/gateway"
)

func main() {
	settingsFlag := flag.String("settings", "", "settings file (defaults to the desktop app's)")
	uiFlag := flag.String("ui", "", "also serve the UI and its API on this loopback address, e.g. 127.0.0.1:4243 (no authentication)")
	flag.Parse()

	a, err := app.Start(app.Options{SettingsPath: *settingsFlag, UI: companion.DistFS})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *uiFlag != "" {
		host, port, err := net.SplitHostPort(*uiFlag)
		if host == "localhost" {
			host = "127.0.0.1"
		}
		if err != nil || (host != "127.0.0.1" && host != "::1") {
			log.Fatal("-ui must be a loopback address")
		}

		ln, err := net.Listen("tcp", net.JoinHostPort(host, port))
		if err != nil {
			log.Fatal(err)
		}

		slog.Warn("serving the settings UI without authentication", "url", "http://"+ln.Addr().String())
		go http.Serve(ln, gateway.LocalOnly(a.UI))
	}

	slog.Info("using settings", "path", a.Settings.Path())

	<-ctx.Done()
}
