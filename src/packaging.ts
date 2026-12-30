import type { Inspection, LocalOptions, PackageJob, PackRequest } from './api';
import { sourceOnly } from './format.ts';

export type Preset = 'mixed' | 'balanced' | 'compact' | 'int8' | 'source' | 'auto';

const names: Record<Preset, string> = {
  mixed: 'Mixed · INT8 dense, INT4 experts',
  balanced: 'Balanced · INT4 with selected INT8 layers',
  compact: 'INT4 · smallest',
  int8: 'INT8 · higher precision',
  source: 'Original decoder weights',
  auto: 'Calibrate to a memory budget',
};

export function presets(model: Inspection) {
  const keys: Preset[] = [];
  if (model.experts4) keys.push('mixed');
  if (model.architecture === 'qwen4_moe') keys.push('balanced');
  keys.push('compact', 'int8', 'source', 'auto');
  return keys.map((value) => ({ value, label: names[value] }));
}

export function makePlan(
  model: Inspection,
  source: string,
  name: string,
  preset: Preset,
  group: number,
  table: PackRequest['table'],
  backend: string,
): PackRequest {
  const plan: PackRequest = {
    source, name,
    bits: preset === 'source' ? 0 : preset === 'mixed' || preset === 'int8' ? 8 : 4,
    profile: preset === 'auto' || preset === 'balanced' ? preset : 'uniform',
  };
  if (model.architecture === 'qwen4_moe') plan.table = table;
  if (model.experts4 && (plan.bits === 4 || preset === 'mixed')) {
    plan.expert_bits = 4;
    plan.expert_group_size = group;
  }
  if (preset === 'auto') plan.backend = backend;
  return plan;
}

export function packageActive(job?: PackageJob) {
  return !!job?.id && !['complete', 'failed', 'cancelled'].includes(job.state);
}

export function storedLayout(model: Inspection) {
  const p = model.package;
  if (model.modelopt_nvfp4) return 'NVIDIA NVFP4';
  if (!p) return '';
  const dense = p.int8_groups?.length ? 'INT4 + INT8' : p.bits ? `INT${p.bits}` : 'Original';
  return p.expert_bits && p.bits !== p.expert_bits ? `${dense} · INT${p.expert_bits} experts` : dense;
}

// Settings can survive a manual replacement of the model folder.
export function runtimeOptions(model: Inspection, options: LocalOptions): LocalOptions {
  if (sourceOnly(model)) {
    const { path, model: id, backend, idle_timeout } = options;
    return { path, model: id, architecture: model.architecture, backend, idle_timeout, bits: 0 };
  }
  const result = { ...options };
  if (model.package || model.modelopt_nvfp4) {
    result.bits = 0;
    delete result.expert_bits;
    delete result.expert_group_size;
  }
  if (!model.predictor || result.backend === 'cpu') delete result.mtp;
  if (!model.routed || result.backend === 'cpu') delete result.expert_cache_mib;
  if (result.backend === 'cpu' || model.package || model.modelopt_nvfp4 || !model.assistant) delete result.assistant;
  return result;
}
