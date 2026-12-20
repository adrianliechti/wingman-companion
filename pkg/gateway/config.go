package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/adrianliechti/wingman-desktop/pkg/settings"
	"github.com/adrianliechti/wingman/config"
	"github.com/adrianliechti/wingman/pkg/auth/static"
)

// parseConfig builds a Wingman configuration for the remote providers.
//
// Wingman reads its configuration from a file and expands environment
// variables in it. The generated file references the API keys through
// variables set only while parsing, so they are never written out.
func parseConfig(s settings.Settings) (*config.Config, error) {
	var buf bytes.Buffer
	env := map[string]string{}

	buf.WriteString("{\"providers\": [")

	n := 0
	for _, p := range s.Providers {
		if p.Disabled || !p.Type.Remote() || len(p.Models) == 0 {
			continue
		}

		if n > 0 {
			buf.WriteString(", ")
		}

		key := fmt.Sprintf("WINGMAN_DESKTOP_TOKEN_%d", n)
		env[key] = p.Token
		n++

		fmt.Fprintf(&buf, "{\"type\": %s, \"token\": \"${%s}\", \"models\": {", quote(string(p.Type)), key)

		for i, id := range p.Models {
			if i > 0 {
				buf.WriteString(", ")
			}
			fmt.Fprintf(&buf, "%s: ", quote(id))

			// Unrecognized IDs are served as chat models.
			if config.DetectModelType(id) == config.ModelTypeAuto {
				buf.WriteString("{\"type\": \"completer\"}")
			} else {
				buf.WriteString("{}")
			}
		}

		buf.WriteString("}}")
	}

	buf.WriteString("]}\n")

	f, err := os.CreateTemp("", "wingman-desktop-*.yaml")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())

	if _, err := f.Write(buf.Bytes()); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}

	for k, v := range env {
		os.Setenv(k, v)
	}
	defer func() {
		for k := range env {
			os.Unsetenv(k)
		}
	}()

	cfg, err := config.Parse(f.Name())
	if err != nil {
		return nil, cleanError(err, f.Name())
	}

	if token := s.Server.Token; token != "" {
		a, err := static.New(token)
		if err != nil {
			cfg.Close()
			return nil, err
		}
		cfg.Authorizers = append(cfg.Authorizers, a)
	}

	return cfg, nil
}

func quote(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}

func cleanError(err error, path string) error {
	msg := strings.ReplaceAll(err.Error(), path+": ", "")
	return fmt.Errorf("gateway configuration: %s", msg)
}
