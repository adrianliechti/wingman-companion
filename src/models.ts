import type { GatewayModel, Preferences } from './api';

const words: Record<string, string> = {
  o1: 'o1', o3: 'o3', o4: 'o4', gpt: 'GPT', mai: 'MAI', glm: 'GLM', aws: 'AWS',
  github: 'GitHub', openai: 'OpenAI', deepseek: 'DeepSeek', vl: 'VL', oss: 'OSS',
  tts: 'TTS', stt: 'STT', asr: 'ASR', gguf: 'GGUF', mlx: 'MLX', nvfp4: 'NVFP4', int4: 'INT4',
};

const snapshot = /-(\d{4}-\d{2}-\d{2}|\d{8})$/;

// Use Wingman Chat's compact names in pickers. The gateway always gets the
// original ID. Preserve decimal versions and distinguish them from sizes.
export function modelName(id: string) {
  const name = id.replace(/^(?:[a-z]{2}|global)\.(?=(?:anthropic|openai|amazon|google|meta|mistral)\.)/i, '')
    .replace(/^(?:anthropic|openai)[./:-]+/i, '')
    .replace(snapshot, '')
    .replace(/([a-z])\.(?=[a-z])/gi, '$1-')
    .replace(/-(\d+)-(\d+)(?=-|$)/g, '-$1.$2')
    .replace(/\b(qwen|gemma|llama)(?=\d)/gi, '$1-');
  return name.split(/[-_\/]+/).filter(Boolean).map((word) => {
    const lower = word.toLowerCase();
    if (Object.hasOwn(words, lower)) return words[lower];
    if (/^a?\d+(?:\.\d+)?[bmkt]$/.test(lower)) return lower.toUpperCase();
    return word[0].toUpperCase() + word.slice(1);
  }).join(' ') || id;
}

const modelTypes = ['completer', 'renderer', 'transcriber', 'synthesizer'];
const alphabetical = new Intl.Collator('en', { numeric: true, sensitivity: 'base' });

export function modelOptions(models: GatewayModel[]) {
  const counts = new Map<string, number>();
  const options = models.map((model) => {
    const label = modelName(model.id);
    const key = model.provider + '\n' + label;
    counts.set(key, (counts.get(key) ?? 0) + 1);
    return { model, label, key };
  });
  options.sort((a, b) =>
    a.model.kind.localeCompare(b.model.kind) ||
    alphabetical.compare(a.model.provider, b.model.provider) ||
    modelTypes.indexOf(a.model.type) - modelTypes.indexOf(b.model.type) ||
    alphabetical.compare(a.label, b.label));
  return options.map(({ model, label, key }) => {
    // Only show a snapshot's date when multiple versions share a name.
    const date = counts.get(key)! > 1 && model.id.match(snapshot)?.[1];
    return { value: model.id, label: date ? `${label} ${date}` : label, group: model.provider };
  });
}

export function modelChoice({ id, type, provider, kind }: GatewayModel): GatewayModel {
  return { id, type, provider, kind };
}

export function rememberModel(model: GatewayModel): Preferences {
  return model.type === 'completer'
    ? { chat_model: modelChoice(model), tool_model: null }
    : { tool_model: modelChoice(model) };
}

// The gateway maps the remote voice names to the corresponding cloud voices.
// Local presets come from the installed checkpoint and can vary by model.
const cloudVoices = ['alloy', 'ash', 'ballad', 'coral', 'echo', 'fable', 'nova', 'onyx', 'sage', 'shimmer', 'verse', 'marin', 'cedar'];
const voiceLanguages: Record<string, string> = {
  ar: 'Arabic', de: 'German', es: 'Spanish', fr: 'French', hi: 'Hindi', it: 'Italian', nl: 'Dutch', pt: 'Portuguese',
};

export function voiceOptions(model: GatewayModel) {
  const voices = model.kind === 'local' ? model.voices ?? [] : cloudVoices;
  return voices.map((value) => {
    const [name, ...parts] = value.split('_');
    const title = voiceLanguages[name] ?? name[0].toUpperCase() + name.slice(1);
    return { value, label: [title, ...parts].join(' ') };
  });
}

export function selectedVoice(model: GatewayModel | undefined, prefs: Preferences) {
  if (!model) return;
  const local = model.kind === 'local';
  const voices = local ? model.voices ?? [] : cloudVoices;
  const saved = local ? prefs.local_voice : prefs.voice;
  if (saved && voices.includes(saved)) return saved;
  return local && voices.includes('casual_male') ? 'casual_male' : voices[0];
}
