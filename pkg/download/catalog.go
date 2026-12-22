// Package download installs the pinned Hugging Face snapshots supported by wingman-engine.
package download

import (
	"embed"
	"encoding/hex"
	"fmt"
	"io"
	"path"
	"strings"
)

// Each manifest starts with the repository and revision from wingman-engine's
// scripts/download-model.sh followed by the corresponding *-files.txt verbatim.
//
//go:embed manifests/*.txt
var manifests embed.FS

type snapshot struct {
	repo, revision string
	files          []file
	size           int64
}

type file struct {
	path, name, sha string
	size            int64
}

func (s snapshot) id() string      { return path.Base(s.repo) }
func (s snapshot) staging() string { return "." + s.id() + "-" + s.revision + ".partial" }

func catalog() []snapshot {
	entries, err := manifests.ReadDir("manifests")
	if err != nil {
		panic(err)
	}
	var result []snapshot
	for _, entry := range entries {
		f, err := manifests.Open("manifests/" + entry.Name())
		if err != nil {
			panic(err)
		}
		s, err := parse(f)
		f.Close()
		if err != nil {
			panic(fmt.Errorf("%s: %w", entry.Name(), err))
		}
		result = append(result, s)
	}
	return result
}

func parse(r io.Reader) (snapshot, error) {
	var s snapshot
	if _, err := fmt.Fscan(r, &s.repo, &s.revision); err != nil {
		return s, err
	}
	for {
		var f file
		_, err := fmt.Fscan(r, &f.size, &f.path, &f.sha)
		if err == io.EOF {
			break
		}
		if err != nil {
			return s, err
		}
		if _, err := hex.DecodeString(f.sha); err != nil || len(f.sha) != 64 || f.size <= 0 {
			return s, fmt.Errorf("invalid manifest entry for %s", f.path)
		}
		// Keep the Diffusers tree. Qwen4 uses tokenizer-compat at the root.
		f.name = f.path
		if !strings.HasPrefix(s.repo, "Qwen/Qwen-Image-") {
			f.name = path.Base(f.path)
		}
		s.files = append(s.files, f)
		s.size += f.size
	}
	return s, nil
}
