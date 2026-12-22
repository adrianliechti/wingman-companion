package companion

import (
	"embed"
	"io/fs"
)

var (
	//go:embed all:dist
	distFS embed.FS

	// DistFS holds the built web UI (npm run build).
	DistFS, _ = fs.Sub(distFS, "dist")
)
