import type { Discovered, DiscoveredList, DownloadModel, LocalOptions, Provider } from './api';
import { runtimeOptions } from './packaging.ts';

export type Task = Exclude<DownloadModel['task'], 'assistant'>;
export type Section = 'Installed' | 'Discover';

export interface Version {
  id: string;
  label?: string;
  download?: DownloadModel;
  helper?: DownloadModel;
  found?: Discovered;
  provider?: Provider;
  options?: LocalOptions;
}

export interface Family {
  key: string;
  name: string;
  task: Task;
  versions: Version[];
}

// Only group known releases. Two user folders with the same architecture can
// have independent settings, package formats and API names.
const releases: Record<string, [string, string?]> = {
  'Muse-Glimmer-1.5-30B-INT4': ['Muse Glimmer 1.5', 'INT4'],
  'Muse-Glimmer-1.5-30B-NVFP4': ['Muse Glimmer 1.5', 'NVFP4'],
  'Qwen4-35B-A3B': ['Qwen 4', 'Original'],
  'Qwen4-35B-A3B-NVFP4': ['Qwen 4', 'NVFP4'],
  'gemma-4-26B-A4B-it': ['Gemma 4', '26B'],
  'Gemma-4-26B-A4B-NVFP4': ['Gemma 4', '26B NVFP4'],
  'gemma-4-31B-it': ['Gemma 4', '31B'],
  'Gemma-4-31B-IT-NVFP4': ['Gemma 4', '31B NVFP4'],
  'NemoChonk-Nano-95B-A7B-Preview': ['Mistral 5 Nano'],
  'Inkling-2-Mini': ['Inkling 2 Mini'],
  'Voxtral-4B-TTS-2603': ['Voxtral TTS'],
  'Voxtral-Mini-4B-Realtime-2602': ['Voxtral Realtime'],
  'whisper-large-v3-turbo': ['Whisper Large v3 Turbo'],
  'Qwen-Image-2.1': ['Qwen Image 2.1', 'Standard'],
  'Qwen-Image-2.1-Turbo': ['Qwen Image 2.1', 'Turbo'],
  'Mistral-Multimodal-Embed-1B': ['Mistral Multimodal Embed'],
  'jina-embeddings-v5.1-omni-small': ['Jina Embeddings'],
  'jina-reranker-v3.5': ['Jina Reranker'],
  'jina-decision-v1': ['Jina Decision'],
};

const releaseOrder = new Map(Object.keys(releases).map((id, i) => [id, i]));

export function installed(v: Version) {
  return !!v.found || !!v.provider || v.download?.state === 'installed' || v.download?.state === 'external';
}

export function remaining(m: DownloadModel) {
  return Math.max(0, m.size - m.bytes - (m.cached_bytes ?? 0));
}

export function cached(m?: DownloadModel) {
  return !!m?.cached_bytes && !remaining(m);
}

function localTask(m?: Discovered, architecture?: string): Task {
  switch (architecture) {
    case 'voxtral_tts': return 'speech';
    case 'voxtral_realtime':
    case 'whisper': return 'transcribe';
    case 'QwenImage21Pipeline': return 'image';
    case 'JinaEmbeddingsV5OmniModel':
    case 'mistral_contrastive': return 'embed';
    case 'JinaForRanking': return 'rerank';
    case 'JinaDecisionV1ForDecision': return 'decide';
  }
  if (m?.speech_generation) return 'speech';
  if (m?.transcription) return 'transcribe';
  if (m?.image_generation) return 'image';
  if (m?.embeddings) return 'embed';
  if (m?.reranking) return 'rerank';
  if (m?.decisions) return 'decide';
  return 'generate';
}

export function families(downloads: DownloadModel[], discovered: DiscoveredList | undefined, providers: Provider[]) {
  const settings = new Map(providers.filter((p) => p.type === 'local').map((p) => [p.id, p]));
  const folders = new Map(discovered?.models?.map((m) => [m.name, m]));
  const catalog = new Map(downloads.map((m) => [m.id, m]));
  const result = new Map<string, Family>();
  for (const id of new Set([...catalog.keys(), ...folders.keys()])) {
    const download = catalog.get(id);
    if (download?.task === 'assistant') continue;
    const found = folders.get(id);
    // Discover offers chat releases. The engine also lists base checkpoints
    // for raw prompts. Keep local folders and partial transfers accessible.
    if (!found && download?.state === 'available' && download.task === 'generate' && !Object.hasOwn(releases, id)) continue;
    const provider = found?.provider ? settings.get(found.provider) : undefined;
    const options = provider?.local && found ? runtimeOptions(found, provider.local) : found?.defaults;
    const [name, label] = download && Object.hasOwn(releases, id) ? releases[id] : [options?.model || id];
    const key = download ? name : 'folder/' + id;
    const task = download?.task ?? localTask(found);
    const family: Family = result.get(key) ?? { key, name, task, versions: [] };
    const helper = catalog.get(id + '-assistant');
    family.versions.push({ id, label, download, helper, found, provider, options });
    result.set(key, family);
  }
  for (const id of discovered?.external ?? []) {
    const provider = settings.get(id);
    if (!provider?.local) continue;
    const key = 'provider/' + id;
    result.set(key, { key, name: provider.local.model, task: localTask(undefined, provider.local.architecture), versions: [{ id, provider, options: provider.local }] });
  }
  const position = (f: Family) => releaseOrder.get(f.versions[0].id) ?? releaseOrder.size;
  return [...result.values()].sort((a, b) => position(a) - position(b) || a.name.localeCompare(b.name));
}

export function versionFor(family: Family, selected?: string) {
  const versions = family.versions;
  return versions.find((v) => v.id === selected)
    ?? versions.find((v) => v.download?.state === 'downloading' || v.helper?.state === 'downloading')
    ?? versions.find(installed)
    ?? versions.find((v) => ['paused', 'failed'].includes(v.download?.state ?? ''))
    ?? versions.find((v) => cached(v.download))
    ?? versions[0];
}

export function groups(list: Family[], section: Section) {
  const local = section === 'Installed';
  const visible = list.filter((f) => f.versions.some(installed) === local);
  const primary = (f: Family) => local ? f.task === 'generate' : cached(versionFor(f).download);
  const first = visible.filter(primary);
  const secondary = local ? 'Speech, images and search' : first.length ? 'More models' : 'Available models';
  return [
    { title: local ? 'Chat and vision' : 'Ready from cache', hint: local ? 'Estimated memory' : 'No download needed', items: first },
    { title: secondary, hint: local ? first.length ? '' : 'Estimated memory' : 'Download size', items: visible.filter((f) => !primary(f)) },
  ].filter((g) => g.items.length);
}
