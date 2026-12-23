import { useEffect, useState } from 'react';
import { Check, RotateCcw, Trash2 } from 'lucide-react';
import { api, type Info, type Inspection, type LocalOptions, type Provider } from '../api';
import { architectureName, autoContext, estimateMemory, formatBytes, formatContext } from '../format';
import { Advanced, Dialog, ErrorText, Field, IconButton, Segmented, Select, Spinner, SwitchField, type Option } from './ui';

const idleChoices: Option<number>[] = [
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

/** Edit a discovered model or an existing local configuration. */
export function LocalModelDialog({
  info,
  initial,
  provider,
  onSave,
  onReset,
  onClose,
}: {
  info?: Info;
  initial: LocalOptions;
  provider?: Provider;
  onSave: (p: Provider) => Promise<void>;
  /** A discovered folder returns to defaults. A legacy external entry can be forgotten. */
  onReset?: { remove: boolean; run: () => Promise<void> };
  onClose: () => void;
}) {
  const [options, setOptions] = useState(initial);
  const [inspection, setInspection] = useState<Inspection>();
  const [error, setError] = useState<string>();
  const [saving, setSaving] = useState(false);

  const set = (patch: Partial<LocalOptions>) => setOptions((o) => ({ ...o, ...patch }));

  useEffect(() => {
    let current = true;
    api.inspect(initial.path)
      .then((result) => { if (current) setInspection(result); })
      .catch((e) => { if (current) setError(e.message); });
    return () => { current = false; };
  }, [initial.path]);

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
        local: speech
          ? { model: options.model, path: options.path, architecture: arch, backend, idle_timeout: options.idle_timeout, bits: 0 }
          : { ...options, architecture: arch },
      }),
    );

  const arch = inspection?.architecture ?? options.architecture;
  const canSave = !!inspection?.supported && options.model.trim() !== '' && !saving;

  const budget = info?.memory.budget;
  const speech = inspection?.supported && (inspection.speech_generation || inspection.transcription) ? inspection : undefined;
  const language = inspection?.supported && !inspection.image_generation && !speech ? inspection : undefined;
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
  const folder = (
    <Field label="Folder" group>
      <span className="selectable truncate text-xs text-fg-muted" title={options.path}>{options.path}</span>
    </Field>
  );
  const idle = (
    <Field label="Unload when idle for">
      <Select value={options.idle_timeout} options={idleChoices} onChange={(v) => set({ idle_timeout: v })} />
    </Field>
  );

  return (
    <Dialog
      title={options.model || 'Local model'}
      onClose={onClose}
      width="max-w-lg"
      footer={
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
          <IconButton className="btn-primary" label="Save" disabled={!canSave} onClick={submit}>
            {saving ? <Spinner /> : <Check />}
          </IconButton>
        </>
      }
    >
      <div className="flex flex-col gap-4">
        {!inspection && !error && !saving && (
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

        {speech && (
          <>
            <p className="hint">
              {speech.speech_generation
                ? 'Reads English text aloud. ' + (speech.watermark ? 'Includes the Perth audio watermark.' : 'This copy has no Perth watermark.')
                : 'Transcribes recordings and detects the spoken language automatically.'}
              {speech.sample_rate && ` Uses ${speech.sample_rate / 1000} kHz mono audio.`}
            </p>
            <div className="grid gap-4 sm:grid-cols-2">
              {device}
              {idle}
            </div>
            <MemoryUse bytes={memory} info={info} />
            {folder}
          </>
        )}

        {language && (
          <>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Context length">
                <Select value={options.context ?? 0} options={contextOptions} onChange={(v) => set({ context: v })} />
              </Field>
              {idle}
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
    </Dialog>
  );
}
