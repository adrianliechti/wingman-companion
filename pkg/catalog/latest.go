package catalog

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/adrianliechti/wingman-desktop/pkg/settings"
)

// family is a model line offered by default. Its newest version in the
// provider's catalog is the one suggested, so new releases are picked up
// without changing this list.
type family struct {
	name string

	// match captures the version and the family name of a plain model ID;
	// dated snapshots and variants (-pro, -live, -preview, …) do not match.
	match *regexp.Regexp
}

// families is the whitelist of current model lines per provider: chat
// models, most capable first, then voice models. Only voice models the
// gateway can serve are listed: gpt-live runs on OpenAI's separate Live
// sessions API. Sources: developers.openai.com/api/docs/models,
// platform.claude.com/docs/en/about-claude/models/overview,
// aistudio.google.com/docs/models and aistudio.google.com/docs/live-api
// (December 2026).
var families = map[settings.ProviderType][]family{
	settings.TypeOpenAI: {
		openAI("astra"), // flagship for the hardest projects
		openAI("sol"),   // everyday work, coding and agents
		openAI("terra"), // fast: visual reasoning, computer use, writing
		openAI("luna"),  // most efficient, high volume

		openAIVoice("realtime"),         // speech-to-speech voice agents
		openAIVoice("realtime-whisper"), // streaming transcription
		openAIVoice("live-transcribe"),  // low-latency transcription
		openAIVoice("transcribe"),       // transcription of recorded audio
	},
	settings.TypeAnthropic: {
		anthropic("fable"),  // demanding reasoning, long-horizon agents
		anthropic("opus"),   // agentic coding and knowledge work
		anthropic("sonnet"), // speed and intelligence
		anthropic("haiku"),  // high volume, low latency
	},
	settings.TypeGemini: {
		gemini("carbon"), // strongest reasoning
		gemini("neon"),   // frontier intelligence, fast
		gemini("helium"), // high volume, subagents

		gemini("live"), // Live API voice agents
	},
}

// gpt-6.3-astra
func openAI(name string) family {
	return family{name, regexp.MustCompile(`^gpt-(\d+(?:\.\d+)*)-(` + name + `)$`)}
}

// gpt-realtime-2.1, gpt-transcribe: voice models put the version last.
func openAIVoice(name string) family {
	return family{name, regexp.MustCompile(`^gpt-(` + name + `)(?:-(\d+(?:\.\d+)*))?$`)}
}

// claude-opus-5-5, claude-opus-6
func anthropic(name string) family {
	return family{name, regexp.MustCompile(`^claude-(` + name + `)-(\d+(?:-\d{1,2})?)$`)}
}

// gemini-4-carbon, gemini-helium
func gemini(name string) family {
	return family{name, regexp.MustCompile(`^gemini-(?:(\d+(?:\.\d+)*)-)?(` + name + `)$`)}
}

// markLatest flags the newest model of each whitelisted family and returns
// the latest models in family order.
func markLatest(t settings.ProviderType, models []Model) []string {
	var ids []string

	for _, f := range families[t] {
		best, bestVersion := -1, []int(nil)

		for i, m := range models {
			version, ok := f.version(m.ID)
			if !ok {
				continue
			}
			if best < 0 || compareVersions(version, bestVersion) > 0 {
				best, bestVersion = i, version
			}
		}

		if best >= 0 {
			models[best].Latest = true
			ids = append(ids, models[best].ID)
		}
	}

	return ids
}

// version parses a model ID of the family into comparable numbers.
func (f family) version(id string) ([]int, bool) {
	m := f.match.FindStringSubmatch(id)
	if m == nil {
		return nil, false
	}

	raw := m[1]
	if raw == f.name {
		raw = m[2] // claude-<family>-<version>
	}

	var version []int
	for part := range strings.FieldsFuncSeq(raw, func(r rune) bool { return r == '.' || r == '-' }) {
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil, false
		}
		version = append(version, n)
	}
	return version, true
}

func compareVersions(a, b []int) int {
	for i := range max(len(a), len(b)) {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x - y
		}
	}
	return 0
}
