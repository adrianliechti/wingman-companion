export type ProviderType = 'local' | 'openai' | 'anthropic' | 'gemini';
export type RemoteType = Exclude<ProviderType, 'local'>;

export interface LocalOptions {
  model: string;
  path: string;
  architecture?: string;
  backend?: string;
  bits: number;
  expert_bits?: number;
  expert_group_size?: number;
  expert_cache_mib?: number;
  kv_bits?: number;
  context?: number;
  mtp?: boolean;
  assistant?: string;
  idle_timeout: number;
}

export interface Provider {
  id: string;
  type: ProviderType;
  name?: string;
  disabled?: boolean;
  token?: string;
  token_hint?: string;
  models?: string[];
  refresh_models?: boolean;
  local?: LocalOptions;
}

export interface Settings {
  server: { address: string };
  /** max_memory is the percent of physical memory local models may use; 0 means 75. */
  engine: { max_memory?: number };
  providers: Provider[];
}

export interface GatewayModel {
  id: string;
  type: string;
  provider: string;
  kind: 'local' | 'remote';
  vision?: boolean;
  voices?: string[];
  streaming_transcription?: boolean;
}

export interface GatewayStatus {
  address: string;
  url: string;
  listening: boolean;
  error?: string;
  models: GatewayModel[] | null;
}

export type ModelState = 'unloaded' | 'loading' | 'ready' | 'unloading' | 'error';

export interface LocalStatus {
  model: string;
  path: string;
  state: ModelState;
  error?: string;
  backend?: string;
  active: number;
  loaded_at?: string;
  last_used?: string;
  unload_at?: string;
  load_seconds?: number;
  memory_bytes?: number;
  context?: number;
  idle_timeout: number;
}

export interface ActivityRecord {
  id: number;
  time: string;
  method: string;
  path: string;
  api: 'openai' | 'anthropic' | 'gemini';
  model?: string;
  provider?: string;
  client?: string;
  stream?: boolean;
  state: 'running' | 'done' | 'error';
  status?: number;
  error?: string;
  duration_ms?: number;
  first_token_ms?: number;
  input_tokens?: number;
  output_tokens?: number;
  cached_tokens?: number;
}

export interface Totals {
  requests: number;
  errors: number;
  input_tokens: number;
  output_tokens: number;
}

/** One model's finished requests on one day. */
export interface UsageRow {
  date: string;
  model: string;
  provider?: string;
  requests: number;
  errors: number;
  input_tokens: number;
  output_tokens: number;
  cached_tokens?: number;
}

/** The window's views. */
export type View = 'models' | 'general' | 'desktop';

export interface Shortcut {
  enabled: boolean;
  shortcut: string;
  error?: string;
}

export interface QuickMessage {
  model: GatewayModel;
  text: string;
  image?: string;
}

export interface Preferences {
  chat_model?: GatewayModel | null;
  tool_model?: GatewayModel | null;
  transcriber?: GatewayModel | null;
  synthesizer?: GatewayModel | null;
  voice?: string | null;
  local_voice?: string | null;
  aspect?: string | null;
  resolution?: string | null;
}

export interface Inspection {
  path: string;
  supported: boolean;
  reason?: string;
  architecture?: string;
  vision?: boolean;
  image_generation?: boolean;
  speech_generation?: boolean;
  transcription?: boolean;
  sample_rate?: number;
  streaming_transcription?: boolean;
  voices?: string[];
  embeddings?: boolean;
  reranking?: boolean;
  decisions?: boolean;
  dimensions?: number;
  audio?: boolean;
  video?: boolean;
  tasks?: string[];
  suggested_model: string;
  assistant?: string;
  predictor: boolean;
  package?: {
    id: string;
    source: string;
    revision?: string;
    bits: number;
    expert_bits?: number;
    expert_group_size?: number;
    int8_groups?: string[];
    table?: string;
  };
  modelopt_nvfp4?: boolean;
  can_pack?: boolean;
  routed?: boolean;
  payload_bytes?: number;
  table_bytes?: number;
  experts4?: Record<string, number>;
  group_savings?: number;
  bits: number[];
  context_limit?: number;
  /** Resident weights by bits option. */
  weight_bytes: Record<string, number>;
  /** Offered context lengths with the KV cache they reserve, by KV bits. */
  contexts: { tokens: number; kv_bytes: Record<string, number> }[];
  assistant_bytes?: number;
  predictor_bytes?: number;
}

export interface Discovered extends Inspection {
  name: string;
  error?: string;
  provider?: string;
  served: boolean;
  defaults: LocalOptions;
}

export interface DiscoveredList {
  dir: string;
  free_bytes?: number;
  models: Discovered[];
  /** Existing provider IDs outside the scanned directory. */
  external: string[];
}

export interface DownloadModel {
  id: string;
  repo: string;
  task: 'generate' | 'image' | 'speech' | 'transcribe' | 'embed' | 'rerank' | 'decide' | 'assistant';
  cached_bytes?: number;
  offline?: boolean;
  weight_bytes?: number;
  gpu_weight_bytes?: number;
  size: number;
  bytes: number;
  state: 'available' | 'downloading' | 'paused' | 'failed' | 'installed' | 'external' | 'blocked';
  error?: string;
}

export interface PackRequest {
  source: string;
  name: string;
  profile: 'uniform' | 'balanced' | 'auto';
  bits: number;
  expert_bits?: number;
  expert_group_size?: number;
  table?: 'int4' | 'fp8' | 'bf16';
  calibration?: string;
  budget_mib?: number;
  backend?: string;
}

export interface PackPlan {
  source_bytes: number;
  output_bytes: number;
  weight_bytes: number;
  table_bytes: number;
  free_bytes: number;
  reference_bytes?: number;
  max_output_bytes?: number;
}

export type PackageAction = PackRequest | { source: string; verify: true };

export interface PackageJob {
  id: string;
  name: string;
  state: '' | 'preparing' | 'waiting' | 'calibrating' | 'writing' | 'verifying' | 'cancelling' | 'complete' | 'cancelled' | 'failed';
  verify?: boolean;
  written?: number;
  total?: number;
  output_bytes?: number;
  error?: string;
}

export interface Info {
  settings_path: string;
  models_dir: string;
  backend: string;
  /** Metal working set or CUDA device capacity. CPU builds have no GPU. */
  gpu?: { backend: 'metal' | 'cuda'; name?: string; memory?: number } | null;
  /** Physical memory and the share local models may use. */
  memory: { total: number; budget: number };
}

async function checked(res: Response) {
  if (!res.ok) {
    let message = `${res.status} ${res.statusText}`;
    try {
      const data = await res.json();
      if (data?.error) message = data.error.message ?? data.error;
    } catch {
      // not JSON
    }
    throw new Error(message);
  }
  return res;
}

async function request<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const res = await checked(await fetch(path, {
    method,
    signal,
    keepalive: method === 'PATCH',
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  }));

  if (res.status === 202 || res.status === 204) {
    return undefined as T;
  }

  return res.json() as Promise<T>;
}

export const api = {
  info: () => request<Info>('GET', '/api/info'),
  settings: () => request<Settings>('GET', '/api/settings'),
  saveSettings: (s: Settings) => request<Settings>('PUT', '/api/settings', {
    ...s,
    providers: s.providers.map(({ models, token_hint, ...provider }) => provider),
  }),

  inspect: (path: string) => request<Inspection>('POST', '/api/local/inspect', { path }),
  discovered: () => request<DiscoveredList>('GET', '/api/local/discovered'),
  rescan: () => request<DiscoveredList>('POST', '/api/local/rescan'),
  previewPackage: (plan: PackRequest, signal?: AbortSignal) =>
    request<PackPlan>('POST', '/api/local/package/preview', plan, signal),
  startPackage: (action: PackageAction) => request<PackageJob>('POST', '/api/local/package', action),
  packageStatus: () => request<PackageJob>('GET', '/api/local/package'),
  cancelPackage: (id: string) => request<PackageJob>('DELETE', `/api/local/package/${encodeURIComponent(id)}`),
  downloads: () => request<DownloadModel[]>('GET', '/api/local/downloads'),
  download: (id: string, pause: boolean) =>
    request<DownloadModel[]>(pause ? 'DELETE' : 'POST', `/api/local/downloads/${encodeURIComponent(id)}`),
  removeDownload: (id: string) =>
    request<DownloadModel[]>('DELETE', `/api/local/downloads/${encodeURIComponent(id)}/files`),
  unload: (model: string) => request<void>('POST', `/api/local/models/${encodeURIComponent(model)}/unload`),

  synthesize: async (model: string, input: string, voice: string | undefined, signal: AbortSignal) => {
    const res = await checked(await fetch('/api/gateway/v1/audio/speech', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ model, input, voice, response_format: 'wav' }),
      signal,
    }));
    const audio = await res.blob();
    const header = await audio.slice(0, 12).text();
    if (audio.size <= 44 || !header.startsWith('RIFF') || !header.endsWith('WAVE')) {
      throw new Error('The model returned no playable WAV audio.');
    }
    return audio.slice(0, audio.size, 'audio/wav');
  },

  transcribe: async (model: string, wav: Blob, signal: AbortSignal) => {
    const body = new FormData();
    body.set('model', model);
    body.set('file', wav, 'recording.wav');
    const res = await checked(await fetch('/api/gateway/v1/audio/transcriptions', { method: 'POST', body, signal }));
    const result = await res.json() as { text?: string };
    const text = result.text?.trim();
    if (!text) throw new Error('No speech detected. Try a clearer recording.');
    return text;
  },

  generateImage: async (model: string, prompt: string, aspect: string, resolution: string | undefined, signal: AbortSignal) => {
    // Wingman's URL response is an inline data URL. It keeps the actual
    // media type even when a cloud provider ignores the PNG preference.
    const result = await request<{ data: { url: string }[] }>(
      'POST',
      '/api/gateway/v1/images/generations',
      { model, prompt, aspect_ratio: aspect, resolution, output_format: 'png', response_format: 'url' },
      signal,
    );
    const url = result.data?.[0]?.url;
    const match = url?.match(/^data:(image\/(?:png|jpeg|webp|gif));base64,./i);
    if (!match) throw new Error('The model returned no supported image.');
    return { type: 'url' as const, value: url, mimeType: match[1].toLowerCase() };
  },

  activity: () => request<{ records: ActivityRecord[]; totals: Totals }>('GET', '/api/activity'),
  clearActivity: () => request<void>('DELETE', '/api/activity'),

  /** Usage of the last days, today included. */
  usage: (days: number) => request<UsageRow[]>('GET', `/api/usage?days=${days}`),

  /** Brings the app's window to the front on a view, opening one if needed;
   * 'chat' opens a chat window of its own. */
  showWindow: (view: View | 'chat') => request<void>('POST', '/api/window', { view }),
  preferences: () => request<Preferences>('GET', '/api/preferences'),
  updatePreferences: (changes: Preferences) => request<Preferences>('PATCH', '/api/preferences', changes),
  shortcut: () => request<Shortcut>('GET', '/api/quick-entry/shortcut'),
  saveShortcut: ({ enabled, shortcut }: Shortcut) =>
    request<Shortcut>('PUT', '/api/quick-entry/shortcut', { enabled, shortcut }),
  showQuickEntry: () => request<void>('POST', '/api/quick-entry/show'),
  hideQuickEntry: () => request<void>('POST', '/api/quick-entry/hide'),
  captureRegion: () => request<string | undefined>('POST', '/api/quick-entry/capture'),
  openChat: (message: QuickMessage) => request<void>('POST', '/api/quick-entry/chat', message),
  takeMessage: (id: string) => request<QuickMessage>('POST', `/api/quick-entry/chat/${encodeURIComponent(id)}`),
  quit: () => request<void>('POST', '/api/quit'),
};

export const providerNames: Record<ProviderType, string> = {
  local: 'Local model',
  openai: 'OpenAI',
  anthropic: 'Anthropic',
  gemini: 'Gemini',
};

export function providerLabel(p: Provider): string {
  if (p.name) return p.name;
  if (p.type === 'local') return p.local?.model || 'Local model';
  return providerNames[p.type];
}
