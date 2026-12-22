package catalog

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/adrianliechti/wingman-companion/pkg/settings"
	"github.com/adrianliechti/wingman/config"
)

// Group by capability so a restricted key can fall back to an older model
// without cluttering a full account. In particular, a transcription-only
// realtime model cannot replace a conversational one.
type group struct {
	families []*regexp.Regexp
	fallback []*regexp.Regexp // first available when none of the families matched
}

// Each pattern matches a whole ID and captures only the version. Short
// numeric components exclude compact dates and build numbers.
const version = `(\d{1,2}(?:\.\d{1,2})*)`

func lines(patterns ...string) []*regexp.Regexp {
	var result []*regexp.Regexp
	for _, pattern := range patterns {
		result = append(result, regexp.MustCompile("^"+pattern+"$"))
	}
	return result
}

var groups = map[settings.ProviderType][]group{
	settings.TypeOpenAI: {
		{
			families: lines("gpt-"+version+"-astra", "gpt-"+version+"-sol", "gpt-"+version+"-terra", "gpt-"+version+"-luna"),
			fallback: lines("gpt-"+version, "gpt-4o", "gpt-4o-mini"),
		},
		// gpt-live itself uses a separate protocol.
		{
			families: lines("gpt-realtime(?:-" + version + ")?"),
			fallback: lines("gpt-realtime(?:-" + version + ")?-mini"),
		},
		{families: lines("gpt-realtime-whisper(?:-"+version+")?", "gpt-realtime-translate(?:-"+version+")?", "gpt-live-transcribe(?:-"+version+")?")},
		{
			families: lines("gpt-transcribe(?:-" + version + ")?"),
			fallback: lines("gpt-4o-transcribe", "gpt-4o-mini-transcribe", "whisper-"+version),
		},
		{
			families: lines("gpt-image-"+version+"-sunburst", "gpt-image-"+version+"-flare"),
			fallback: lines("gpt-image-" + version),
		},
		{families: lines("gpt-4o-mini-tts")},
		{families: lines("text-embedding-"+version+"-large", "text-embedding-"+version+"-small")},
	},
	settings.TypeAnthropic: {
		{families: lines(
			`claude-fable-(\d{1,2}(?:-\d{1,2})?)`,
			`claude-opus-(\d{1,2}(?:-\d{1,2})?)`,
			`claude-sonnet-(\d{1,2}(?:-\d{1,2})?)`,
			`claude-haiku-(\d{1,2}(?:-\d{1,2})?)`,
		)},
	},
	settings.TypeGemini: {
		{
			families: lines("gemini-(?:"+version+"-)?carbon", "gemini-(?:"+version+"-)?neon", "gemini-(?:"+version+"-)?helium"),
			fallback: lines("gemini-"+version+"-pro", "gemini-"+version+"-flash", "gemini-"+version+"-flash-lite"),
		},
		{families: lines("gemini-(?:"+version+"-)?live", "gemini-"+version+"-live-translate")},
		{families: lines("gemini-" + version + "-transcribe-live"), fallback: lines("gemini-transcribe-live-" + version)},
		{families: lines("gemini-" + version + "-transcribe"), fallback: lines("gemini-transcribe-" + version)},
		{families: lines("gemini-nano-banana-" + version), fallback: lines("gemini-"+version+"-flash-image", "gemini-"+version+"-pro-image")},
		{families: lines("gemini-"+version+"-flash-tts", "gemini-embedding-"+version)},
	},
}

func selectModels(t settings.ProviderType, models []Model) []Model {
	result := []Model{}
	for _, g := range groups[t] {
		before := len(result)
		for _, pattern := range g.families {
			if m := newest(pattern, models); m.ID != "" {
				result = append(result, m)
			}
		}
		if len(result) == before {
			for _, pattern := range g.fallback {
				if m := newest(pattern, models); m.ID != "" {
					result = append(result, m)
					break
				}
			}
		}
	}
	for i := range result {
		result[i].Type = string(config.DetectModelType(result[i].ID))
	}
	return result
}

func newest(pattern *regexp.Regexp, models []Model) Model {
	var best Model
	var bestVersion []int
	for _, m := range models {
		match := pattern.FindStringSubmatch(m.ID)
		if match == nil {
			continue
		}
		if len(match) == 1 {
			return m
		}
		var v []int
		for part := range strings.FieldsFuncSeq(match[1], func(r rune) bool { return r == '.' || r == '-' }) {
			n, _ := strconv.Atoi(part)
			v = append(v, n)
		}
		if best.ID == "" || slices.Compare(v, bestVersion) > 0 {
			best, bestVersion = m, v
		}
	}
	return best
}
