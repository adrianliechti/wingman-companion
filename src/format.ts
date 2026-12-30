import type { Info, Inspection } from './api';


export function formatTokens(n?: number): string {
  if (!n) return '0';
  if (n < 1000) return String(n);
  if (n < 1_000_000) return `${(n / 1000).toFixed(n < 10_000 ? 1 : 0)}k`;
  return `${(n / 1_000_000).toFixed(1)}M`;
}

export function formatDuration(ms?: number): string {
  if (ms === undefined) return '';
  if (ms < 1000) return `${Math.round(ms)} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`;
  const m = Math.floor(ms / 60_000);
  const s = Math.round((ms % 60_000) / 1000);
  return `${m}m ${s}s`;
}

export function formatTime(iso: string): string {
  return new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' });
}

export function formatBytes(n?: number): string {
  if (!n) return '';
  const gb = n / 1e9;
  if (gb >= 1) return `${gb.toFixed(1)} GB`;
  if (n >= 1e6) return `${Math.round(n / 1e6)} MB`;
  return `${Math.max(1, Math.round(n / 1e3))} KB`;
}

/** Formats a countdown like 4:05 or 1:02:03. */
export function formatCountdown(ms: number): string {
  const total = Math.max(0, Math.ceil(ms / 1000));
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  const pad = (v: number) => String(v).padStart(2, '0');
  return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${m}:${pad(s)}`;
}

export function formatIdle(seconds: number): string {
  if (!seconds) return 'Always loaded';
  if (seconds < 3600) return `${Math.round(seconds / 60)} min`;
  return `${Math.round(seconds / 3600)} h`;
}

export const architectures: Record<string, string> = {
  qwen4_moe: 'Qwen4',
  gemma4: 'Gemma 4',
  muse_glimmer: 'Muse Glimmer',
  mistral5_nano: 'Mistral 5 Nano',
  inkling2_loop: 'Inkling 2',
  QwenImage21Pipeline: 'Qwen-Image 2.1',
  voxtral_tts: 'Voxtral TTS',
  voxtral_realtime: 'Voxtral Realtime',
  mistral_contrastive: 'Mistral Multimodal Embed',
  JinaEmbeddingsV5OmniModel: 'Jina Embeddings',
  JinaForRanking: 'Jina Reranker',
  JinaDecisionV1ForDecision: 'Jina Decision',
  whisper: 'Whisper',
};

export function architectureName(architecture?: string): string {
  return architectures[architecture ?? ''] ?? architecture ?? 'Local model';
}

/** 131072 → "128K", 1048576 → "1M". */
export function formatContext(tokens: number): string {
  if (tokens >= 1048576 && tokens % 1048576 === 0) return `${tokens / 1048576}M`;
  if (tokens >= 1024 && tokens % 1024 === 0) return `${tokens / 1024}K`;
  return tokens.toLocaleString();
}

type SourceModel = Pick<Inspection, 'speech_generation' | 'transcription' | 'embeddings' | 'reranking'>;
type Sizes = SourceModel & Pick<Inspection, 'bits' | 'image_generation' | 'weight_bytes' | 'experts4' | 'group_savings' |
  'contexts' | 'assistant_bytes' | 'predictor_bytes'>;

/** These operations have no configurable decoder, KV cache or predictor. */
export function sourceOnly(m: SourceModel) {
  return !!(m.speech_generation || m.transcription || m.embeddings || m.reranking);
}

interface Choice {
  bits: number;
  expert_bits?: number;
  expert_group_size?: number;
  backend?: string;
  kv_bits?: number;
  context?: number;
  assistant?: string;
  mtp?: boolean;
}

/** Weights, KV cache and draft model at a context length; mirrors Inspection.MemoryBytes. */
export function estimateMemory(sizes: Sizes, choice: Choice, tokens: number): number {
  if (sourceOnly(sizes)) return sizes.weight_bytes[0] ?? 0;
  const bits = sizes.image_generation && choice.backend === 'cpu' ? 0 : choice.bits;
  let bytes = sizes.weight_bytes[bits] || sizes.weight_bytes[sizes.bits[0]] || 0;
  const mixed = sizes.experts4?.[bits];
  if (mixed && sizes.experts4) {
    const expertBits = choice.expert_bits || bits;
    if (expertBits === 4) bytes = mixed - (choice.expert_group_size === 64 ? sizes.group_savings ?? 0 : 0);
    if (expertBits === 8) bytes = mixed + sizes.weight_bytes[8] - sizes.experts4[8];
  }
  if (!bytes || sizes.image_generation) return bytes;
  const kvBits = choice.kv_bits === 8 || choice.kv_bits === 4 ? choice.kv_bits : 32;
  const size = sizes.contexts.find((c) => c.tokens >= tokens) ?? sizes.contexts.at(-1);
  if (size) bytes += size.kv_bytes[kvBits] ?? 0;
  if (choice.assistant) bytes += sizes.assistant_bytes ?? 0;
  if (choice.mtp) bytes += sizes.predictor_bytes ?? 0;
  return bytes;
}

/** The automatic context length; mirrors Inspection.AutoContext. */
export function autoContext(sizes: Sizes, choice: Choice, budget?: number): number {
  let best = sizes.contexts[0]?.tokens ?? 0;
  for (const c of sizes.contexts) {
    if (!budget) {
      if (c.tokens <= 32768) best = c.tokens;
    } else if (estimateMemory(sizes, choice, c.tokens) <= budget) {
      best = c.tokens;
    }
  }
  return best;
}

/** The context a model runs with: its setting, or the automatic choice. */
export function effectiveContext(sizes: Sizes, choice: Choice, budget?: number): number {
  return choice.context || autoContext(sizes, choice, budget);
}

/** Shortens a path in the home folder to ~/…. */
export function shortPath(path: string, info?: Info) {
  const home = info?.settings_path.match(/^(\/Users\/[^/]+|\/home\/[^/]+)/)?.[1];
  return home && path.startsWith(home) ? '~' + path.slice(home.length) : path;
}
