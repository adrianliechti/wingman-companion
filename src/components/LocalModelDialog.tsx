import { useEffect, useState, type ReactNode } from 'react';
import { Check, FolderOpen, Plus, RotateCcw, Trash2 } from 'lucide-react';
import { api, type Info, type Inspection, type LocalOptions, type Provider } from '../api';
import { architectureName, autoContext, estimateMemory, formatBytes, formatContext } from '../format';
import { Advanced, Dialog, ErrorText, Field, IconButton, Segmented, Select, Spinner, SwitchField, type Option } from './ui';

export const idleChoices: Option<number>[] = [
  { value: 60, label: '1 minute' },
  { value: 300, label: '5 minutes' },
  { value: 900, label: '15 minutes' },
  { value: 3600, label: '1 hour' },
  { value: 0, label: 'Never' },
];

const shippedWeights = ['muse_glimmer', 'inkling2_loop', 'mistral5_nano'];

function weightsLabel(bits: number, architecture?: string) {
  if (bits === 4) return shippedWeights.includes(architecture ?? '') ? 'As shipped' : '4-bit';
  if (bits === 8) return '8-bit';
  return 'Original';
}

function weightsHint(bits: number, architecture?: string) {
  if (architecture === 'mistral5_nano') {
    return bits === 8 ? 'Packs the dense layers to 8-bit and keeps the MXFP4 experts.' : 'The original BF16 and MXFP4 mix.';
  }
  if (bits === 4) return shippedWeights.includes(architecture ?? '') ? 'The weights as downloaded.' : 'Smallest and fastest. The default.';
  if (bits === 8) return 'Closer to the original, about twice the memory of 4-bit.';
  return 'Unpacked source weights. Needs the most memory.';
}

function backendOptions(info?: Info, current?: string): Option<string>[] {
  const gpu = info?.backend === 'metal' ? { value: 'metal', label: 'GPU' } : { value: 'cuda', label: 'GPU (CUDA)' };
  const options = [gpu, { value: 'cpu', label: 'CPU' }];
  if (current && !options.some((o) => o.value === current)) options.unshift({ value: current, label: current });
  return options;
}

/** Estimated share of the same budget the loader uses. */
function MemoryUse({ bytes, info }: { bytes: number; info?: Info }) {
  const budget = info?.memory.budget ?? 0;
  const over = !!budget && bytes > budget;
  const share = budget ? Math.min(1, bytes / budget) : 0;

  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex items-baseline justify-between gap-2 text-xs">
        <span className={over ? 'font-medium text-warning' : 'text-fg-muted'}>
          {over ? 'Over budget · loads alone' : 'Estimated memory'}
        </span>
        <span className="tabular text-fg-muted">
          about {formatBytes(bytes)}
          {budget ? ` of ${formatBytes(budget)} budget` : ''}
        </span>
      </div>
      {budget > 0 && (
        <div className="h-1 overflow-hidden rounded-full bg-bg-elevated">
          <div className={`h-full rounded-full ${over ? 'bg-warning' : 'bg-fg-dim'}`} style={{ width: `${share * 100}%` }} />
        </div>
      )}
    </div>
  );
}

/**
 * Downloads a model, adds a folder or edits a model. Name, context and idle
 * unloading come first; the engine's tuning options sit under Advanced.
 */
export function LocalModelDialog({
  info,
  downloads,
  provider,
  defaults,
  onSave,
  onReset,
  onClose,
}: {
  info?: Info;
  downloads: ReactNode;
  provider?: Provider;
  defaults?: LocalOptions;
  onSave: (p: Provider) => Promise<void>;
  /** Removes the entry: back to defaults inside the models folder, gone outside it. */
  onReset?: { remove: boolean; run: () => Promise<void> };
  onClose: () => void;
}) {
  const initial = provider?.local ?? defaults;
  const adding = !initial;
  const [source, setSource] = useState('download');
  const showDownloads = adding && source === 'download';

  const [path, setPath] = useState(initial?.path ?? '');
  const [options, setOptions] = useState<LocalOptions>(
    initial ?? { model: '', path: '', bits: 4, kv_bits: 32, context: 0, idle_timeout: 300, backend: info?.backend },
  );
  const [inspection, setInspection] = useState<Inspection>();
  const [inspecting, setInspecting] = useState(false);
  const [error, setError] = useState<string>();
  const [saving, setSaving] = useState(false);

  const set = (patch: Partial<LocalOptions>) => setOptions((o) => ({ ...o, ...patch }));

  const inspect = async (dir: string) => {
    if (!dir.trim()) return;
    setInspecting(true);
    setError(undefined);
    try {
      const result = await api.inspect(dir);
      setInspection(result);
      setPath(result.path);
      if (adding) {
        setOptions({
          path: result.path,
          architecture: result.architecture,
          model: result.suggested_model,
          backend: info?.backend,
          bits: result.bits[0] ?? 4,
          idle_timeout: result.image_generation ? 0 : 300,
        });
      }
    } catch (e) {
      setInspection(undefined);
      setError((e as Error).message);
    } finally {
      setInspecting(false);
    }
  };

  useEffect(() => {
    if (initial?.path) inspect(initial.path);
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  const choose = async () => {
    try {
      const { path } = await api.pickFolder();
      if (path) inspect(path);
    } catch (e) {
      setError((e as Error).message);
    }
  };

  const run = async (action: () => Promise<void>) => {
    setSaving(true);
    setError(undefined);
    try {
      await action();
    } catch (e) {
      setError((e as Error).message);
      setSaving(false);
    }
  };

  const submit = () =>
    run(() =>
      onSave({
        ...(provider ?? { id: '', type: 'local' }),
        type: 'local',
        local: { ...options, path, architecture: inspection?.architecture ?? options.architecture },
      }),
    );

  const arch = inspection?.architecture ?? options.architecture;
  const canSave = !!inspection?.supported && path === inspection.path && options.model.trim() !== '' && !inspecting && !saving;

  const budget = info?.memory.budget;
  const language = inspection?.supported && !inspection.image_generation ? inspection : undefined;
  const auto = language ? autoContext(language, options, budget) : 0;
  const context = options.context || auto;
  const memory = inspection?.supported ? estimateMemory(inspection, options, context) : 0;

  const contextOptions: Option<number>[] = language
    ? [
        { value: 0, label: `Automatic · ${formatContext(auto)}` },
        ...language.contexts.map((c) => {
          const bytes = estimateMemory(language, options, c.tokens);
          const fits = !budget || bytes <= budget;
          return {
            value: c.tokens,
            label: `${formatContext(c.tokens)} · ${formatBytes(bytes)}`,
            group: fits ? undefined : 'May not fit in memory',
          };
        }),
      ]
    : [];

  // A saved context longer than the model allows is offered as is.
  if (options.context && language && !language.contexts.some((c) => c.tokens === options.context)) {
    contextOptions.push({ value: options.context, label: formatContext(options.context) });
  }

  const speculative = inspection?.predictor ? !!options.mtp : !!options.assistant;
  const backend = options.backend ?? info?.backend ?? 'cpu';
  const device = (
    <Field label="Runs on" group>
      <Segmented
        label="Runs on"
        value={backend}
        options={backendOptions(info, options.backend)}
        onChange={(backend) => set(inspection?.image_generation && backend === 'cpu' ? { backend, bits: 0 } : { backend })}
      />
    </Field>
  );
  const folder = !adding && (
    <Field label="Folder" group>
      <span className="selectable truncate text-xs text-fg-muted" title={path}>{path}</span>
    </Field>
  );

  const content = showDownloads
    ? downloads
    : (
      <div className="flex flex-col gap-4">
        {adding && (
          <Field label="Folder" hint="Choose a folder containing a downloaded model." group>
            <div className="flex gap-1.5">
              <input
                className="input"
                aria-label="Model folder"
                value={path}
                placeholder="/path/to/model"
                onChange={(e) => setPath(e.target.value)}
                onBlur={() => path !== inspection?.path && inspect(path)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') inspect(path);
                }}
                spellCheck={false}
              />
              {info?.picker && (
                <IconButton className="btn-secondary" label="Choose folder" onClick={choose}>
                  <FolderOpen />
                </IconButton>
              )}
            </div>
          </Field>
        )}

        {inspecting && (
          <div className="flex items-center gap-2 text-xs text-fg-dim">
            <Spinner /> Reading the model…
          </div>
        )}

        <ErrorText>{error}</ErrorText>

        {inspection && !inspection.supported && (
          <ErrorText>This model isn't supported yet{inspection.reason ? `: ${inspection.reason}` : '.'}</ErrorText>
        )}

        {inspection?.supported && (
          <Field
            label="Name"
            hint={`${architectureName(arch)}${inspection.vision ? ' with vision' : ''}. Apps use this name to pick the model.`}
          >
            <input className="input" value={options.model} onChange={(e) => set({ model: e.target.value })} spellCheck={false} />
          </Field>
        )}

        {inspection?.supported && inspection.image_generation && (
          <>
            <p className="hint">Generates images from text. Wingman releases the model after each request.</p>
            {device}
            {backend !== 'cpu' && (
              <Field label="Diffusion weights" hint="Lower precision uses less GPU memory and can change the image." group>
                <Segmented
                  label="Diffusion weights"
                  value={options.bits}
                  options={inspection.bits.map((b) => ({ value: b, label: weightsLabel(b) }))}
                  onChange={(bits) => set({ bits })}
                />
              </Field>
            )}
            {memory > 0 && <MemoryUse bytes={memory} info={info} />}
            {folder}
          </>
        )}

        {language && (
          <>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Context length">
                <Select value={options.context ?? 0} options={contextOptions} onChange={(v) => set({ context: v })} />
              </Field>
              <Field label="Unload when idle for">
                <Select value={options.idle_timeout} options={idleChoices} onChange={(v) => set({ idle_timeout: v })} />
              </Field>
            </div>

            <MemoryUse bytes={memory} info={info} />

            <p className="-mt-2 hint">
              Coding agents need 64K or more. Automatic picks the longest context the model supports that fits in
              memory.
            </p>

            <Advanced>
              {language.bits.length > 1 && (
                <Field label="Weights" hint={weightsHint(options.bits, arch)} group>
                  <Segmented
                    label="Weights"
                    value={options.bits}
                    options={language.bits.map((b) => ({ value: b, label: weightsLabel(b, arch) }))}
                    onChange={(bits) => set({ bits })}
                  />
                </Field>
              )}

              <Field
                label="KV cache"
                hint="8-bit and 4-bit fit longer contexts in less memory, with slightly different output. On Apple GPUs they are also slower."
                group
              >
                <Segmented
                  label="KV cache"
                  value={options.kv_bits ?? 32}
                  options={[
                    { value: 32, label: 'Full precision' },
                    { value: 8, label: '8-bit' },
                    { value: 4, label: '4-bit' },
                  ]}
                  onChange={(kv_bits) => set({ kv_bits })}
                />
              </Field>

              {device}

              {(language.predictor || language.assistant) && (
                <SwitchField
                  label="Speculative decoding"
                  hint={
                    language.predictor
                      ? `Drafts several tokens at once with the ${arch === 'inkling2_loop' ? 'DSpark predictor' : 'built-in predictor'}. GPU only.`
                      : `Drafts several tokens at once with the DFlash-2 assistant next to the model${
                          language.assistant_bytes ? `, about ${formatBytes(language.assistant_bytes)} more memory` : ''
                        }.`
                  }
                  checked={speculative}
                  onChange={(on) =>
                    language.predictor ? set({ mtp: on }) : set({ assistant: on ? language.assistant : '' })
                  }
                />
              )}

              {folder}
            </Advanced>
          </>
        )}
      </div>
    );

  return (
    <Dialog
      title={adding ? 'Add local model' : options.model || 'Local model'}
      onClose={onClose}
      width="max-w-lg"
      headerAction={adding && (
        <div className="w-48">
          <Segmented
            label="Model source"
            value={source}
            options={[
              { value: 'download', label: 'Download' },
              { value: 'folder', label: 'From folder' },
            ]}
            onChange={setSource}
          />
        </div>
      )}
      footer={!showDownloads && (
        <>
          {onReset && (
            <IconButton
              className={onReset.remove ? 'btn-danger mr-auto' : 'btn-ghost mr-auto'}
              label={onReset.remove ? 'Remove' : 'Reset to defaults'}
              disabled={saving}
              onClick={() => run(onReset.run)}
            >
              {onReset.remove ? <Trash2 /> : <RotateCcw />}
            </IconButton>
          )}
          <IconButton className="btn-primary" label={adding ? 'Add' : 'Save'} disabled={!canSave} onClick={submit}>
            {saving ? <Spinner /> : adding ? <Plus /> : <Check />}
          </IconButton>
        </>
      )}
    >
      {content}
    </Dialog>
  );
}
