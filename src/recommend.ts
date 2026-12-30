import type { Info, Inspection, LocalOptions } from './api';
import { autoContext, estimateMemory, formatBytes, formatContext, sourceOnly } from './format.ts';
import { storedLayout, type Preset } from './packaging.ts';

const GiB = 1024 ** 3;

/** Only a planning limit. The model manager always accounts for the full decoder. */
export function computer(info: Info | undefined, backend: string) {
  const gpu = info?.gpu?.backend === backend ? info.gpu : undefined;
  const name = backend === 'cpu' ? 'CPU' : gpu?.name || (backend === 'metal' ? 'Metal' : 'CUDA');
  const budget = info?.memory.budget ?? 0;
  const capacity = backend === 'cpu' ? budget : gpu?.memory ?? 0;
  const limit = Math.min(budget, capacity);
  const label = capacity < budget ? (backend === 'metal' ? 'Metal working set' : 'GPU memory') : 'model budget';
  // Leave space for activations, temporary allocations and the device runtime.
  const target = limit - Math.min(2 * GiB, limit / 10);
  const issue = !budget ? 'Memory budget unavailable.' : !capacity ? 'GPU memory unavailable.' : '';
  return { name, label, limit, target, issue };
}

export type Computer = ReturnType<typeof computer>;
type Layout = Pick<LocalOptions, 'bits' | 'expert_bits' | 'expert_group_size'>;
type Tuning = Layout & Pick<LocalOptions, 'context' | 'kv_bits' | 'expert_cache_mib'>;
export type Suggestion = {
  tuning: Tuning;
  tokens: number;
  bytes: number;
  fit: 'comfortable' | 'tight' | 'over';
};

// In order of preference. Keep shipped formats intact and use the model's
// reported layouts only. For text, we aim for a smaller model even on a big GPU.
function layouts(m: Inspection, backend: string): Layout[] {
  if (m.package || m.modelopt_nvfp4 || sourceOnly(m)) return [{ bits: 0 }];
  if (m.image_generation) {
    return (backend === 'cpu' ? [0] : [0, 8, 4]).filter((bits) => m.bits.includes(bits)).map((bits) => ({ bits }));
  }
  if (m.architecture === 'mistral5_nano') {
    return (backend === 'cuda' ? [8, 4] : [4, 8]).filter((bits) => m.bits.includes(bits)).map((bits) => ({ bits }));
  }
  const list: Layout[] = [];
  if (m.bits.includes(8)) list.push({ bits: 8 });
  if (m.bits.includes(8) && m.experts4?.[8]) {
    list.push({ bits: 8, expert_bits: 4 });
    if (m.group_savings) list.push({ bits: 8, expert_bits: 4, expert_group_size: 64 });
  }
  if (m.bits.includes(4)) {
    list.push({ bits: 4 });
    if (m.experts4 && m.group_savings) list.push({ bits: 4, expert_group_size: 64 });
  }
  if (!list.length && m.bits.includes(0)) list.push({ bits: 0 });
  return list;
}

/** Preserve a chosen window when possible. For Automatic, first aim for
 * 32K, then spend any remaining room on context at the selected precision.
 * Keep the stored Automatic setting only when the loader would pick that size. */
export function suggest(m: Inspection, options: LocalOptions, info?: Info): Suggestion | undefined {
  const backend = options.backend || info?.backend || 'cpu';
  const { limit, target } = computer(info, backend);
  if (!m.supported || !limit) return;
  const text = !m.image_generation && !sourceOnly(m);
  if (text && !m.contexts.length) return;
  const contexts = m.contexts.map((c) => c.tokens);
  const max = contexts.at(-1) ?? 0;
  const requested = text ? Math.min(options.context || 32768, max) : 0;
  const windows = [requested, ...contexts.filter((n) => n < requested).reverse()];
  const choices = layouts(m, backend).filter((l) => m.weight_bytes[l.bits] > 0);
  let smallest: Suggestion | undefined;
  for (const threshold of [target, limit]) {
    for (const tokens of windows) {
      const size = m.contexts.find((c) => c.tokens >= tokens);
      for (const kv of text ? [32, 8, 4] : [0]) {
        if (text && !size?.kv_bytes[kv]) continue;
        for (const layout of choices) {
          const tuning: Tuning = { bits: layout.bits, expert_bits: layout.expert_bits, expert_group_size: layout.expert_group_size };
          if (text) tuning.kv_bits = kv;
          const active = { ...options, ...tuning, backend };
          const bytes = estimateMemory(m, active, tokens);
          if (!bytes) continue;
          if (!smallest || bytes < smallest.bytes) smallest = { tuning, bytes, tokens, fit: 'over' };
          if (bytes > threshold) continue;

          let window = tokens;
          if (text) {
            if (!options.context) {
              window = autoContext(m, active, threshold);
              if (backend !== 'cpu' && ['muse_glimmer', 'mistral5_nano', 'qwen4_moe'].includes(m.architecture ?? '')) {
                window = Math.min(window, 131072);
              }
            }
            tuning.context = !options.context && autoContext(m, active, info?.memory.budget) === window ? 0 : window;
          }
          // Tested on the 32 GiB M4 with NVIDIA's Qwen4. Staging limits GPU
          // allocations, but mapped expert data can still occupy system RAM.
          if (m.routed && backend !== 'cpu') {
            if (options.expert_cache_mib) tuning.expert_cache_mib = options.expert_cache_mib;
            else if (m.modelopt_nvfp4 && m.architecture === 'qwen4_moe' && backend === 'metal' &&
                m.weight_bytes[0] > limit * 0.85) tuning.expert_cache_mib = 4096;
          }
          return { tuning, tokens: window, bytes: estimateMemory(m, active, window), fit: threshold === target ? 'comfortable' : 'tight' };
        }
      }
    }
  }
  return smallest;
}

export function sameLayout(t: Layout, o: Layout) {
  return t.bits === o.bits && (t.expert_bits || t.bits) === (o.expert_bits || o.bits) &&
    (t.expert_group_size || 32) === (o.expert_group_size || 32);
}

export function matches(s: Suggestion, o: LocalOptions) {
  const t = s.tuning;
  return sameLayout(t, o) && (t.context === undefined || t.context === (o.context || 0)) &&
    (t.kv_bits === undefined || t.kv_bits === (o.kv_bits || 32)) &&
    (!t.expert_cache_mib || t.expert_cache_mib === o.expert_cache_mib);
}

export function copySettings(s: Suggestion): { preset: Preset; group: number } {
  const { bits, expert_bits, expert_group_size } = s.tuning;
  return {
    preset: bits === 8 ? expert_bits === 4 ? 'mixed' : 'int8' : 'compact',
    group: expert_group_size || 32,
  };
}

export function precision(m: Inspection, t: Layout) {
  if (m.package || m.modelopt_nvfp4) return storedLayout(m);
  if (sourceOnly(m) || !t.bits) return 'Original weights';
  if (t.bits === 4 && ['mistral5_nano', 'inkling2_loop', 'muse_glimmer'].includes(m.architecture ?? '')) return 'As shipped';
  if (m.architecture === 'mistral5_nano') return '8-bit dense layers';
  if (t.expert_bits === 4 && t.bits === 8) return 'Mixed precision';
  return `${t.bits}-bit weights`;
}

export function summary(m: Inspection, s: Suggestion) {
  const { tuning: t, tokens } = s;
  const parts = [precision(m, t)];
  if (tokens) parts.push(`${formatContext(tokens)} context`);
  if (t.kv_bits && t.kv_bits !== 32) parts.push(`${t.kv_bits}-bit KV`);
  if (t.expert_cache_mib) {
    const n = t.expert_cache_mib;
    parts.push(`${n % 1024 ? n + ' MiB' : n / 1024 + ' GiB'} expert cache`);
  }
  return parts.join(' · ');
}

export function margin(bytes: number, pc: Computer) {
  if (!bytes || !pc.limit) return pc.issue || 'Memory estimate unavailable.';
  const room = pc.limit - bytes;
  if (room < 0) return `${formatBytes(-room)} over the ${pc.label}.`;
  if (bytes > pc.target) return 'Little room for temporary buffers.';
  return `Leaves ${formatBytes(room)} for temporary buffers.`;
}
