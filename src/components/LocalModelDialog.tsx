import { useEffect, useState } from 'react';
import { Check, PackagePlus, RotateCcw, ShieldCheck, Trash2 } from 'lucide-react';
import { api, type Info, type Inspection, type LocalOptions, type PackageAction, type Provider } from '../api';
import { architectureName, autoContext, estimateMemory, formatBytes, formatContext, sourceOnly } from '../format';
import { runtimeOptions, storedLayout } from '../packaging';
import { computer } from '../recommend';
import { MemoryUse, ModelAdvice } from './ModelAdvice';
import { PackageDialog } from './Packages';
import { Advanced, Dialog, ErrorText, Field, IconButton, Segmented, Select, Spinner, SwitchField, type Option } from './ui';

const idleChoices: Option<number>[] = [
  { value: 60, label: '1 minute' },
  { value: 300, label: '5 minutes' },
  { value: 900, label: '15 minutes' },
  { value: 3600, label: '1 hour' },
  { value: 0, label: 'Never' },
];

const shippedWeights = ['muse_glimmer', 'inkling2_loop', 'mistral5_nano'];

function expertCacheChoices(current = 0): Option<number>[] {
  const choices = [0, 2048, 4096, 8192, 12288, 16384];
  if (!choices.includes(current)) choices.push(current);
  return choices.map((value) => ({
    value,
    label: value === 0 ? 'Keep all experts on GPU' : value % 1024 ? `${value} MiB` : `${value / 1024} GiB`,
  }));
}

function weightsLabel(bits: number, architecture?: string) {
  if (bits === 4) return shippedWeights.includes(architecture ?? '') ? 'As shipped' : '4-bit';
  if (bits === 8) return '8-bit';
  return 'Original';
}

function weightsHint(bits: number, architecture?: string) {
  if (architecture === 'mistral5_nano') {
    return bits === 8 ? 'Packs the dense layers to 8-bit and keeps the MXFP4 experts.' : 'The original BF16 and MXFP4 mix.';
  }
  if (bits === 4) return shippedWeights.includes(architecture ?? '') ? 'The weights as downloaded.' : 'Uses less memory. The default.';
  if (bits === 8) return 'Closer to the original, about twice the memory of 4-bit.';
  return 'Unpacked source weights. Needs the most memory.';
}

function backendOptions(info?: Info, current?: string): Option<string>[] {
  const options = [{ value: 'cpu', label: 'CPU' }];
  if (info?.gpu) options.unshift({ value: info.gpu.backend, label: info.gpu.backend === 'metal' ? 'GPU' : 'GPU (CUDA)' });
  if (current && !options.some((o) => o.value === current)) options.unshift({ value: current, label: current });
  return options;
}

/** Edit a discovered model or an existing local configuration. */
export function LocalModelDialog({
  info,
  initial,
  provider,
  folderName,
  packageBusy,
  onPackage,
  onSave,
  onReset,
  onClose,
}: {
  info?: Info;
  initial: LocalOptions;
  provider?: Provider;
  folderName?: string;
  packageBusy: boolean;
  onPackage: (action: PackageAction) => Promise<void>;
  onSave: (p: Provider) => Promise<void>;
  /** A discovered folder returns to defaults. A legacy external entry can be forgotten. */
  onReset?: { remove: boolean; run: () => Promise<void> };
  onClose: () => void;
}) {
  const [options, setOptions] = useState(initial);
  const [inspection, setInspection] = useState<Inspection>();
  const [error, setError] = useState<string>();
  const [saving, setSaving] = useState(false);
  const [creating, setCreating] = useState(false);

  const set = (patch: Partial<LocalOptions>) => setOptions((o) => ({ ...o, ...patch }));

  useEffect(() => {
    let current = true;
    api.inspect(initial.path)
      .then((result) => {
        if (!current) return;
        setInspection(result);
        setOptions((o) => runtimeOptions(result, o));
      })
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
        local: { ...options, architecture: arch, backend },
      }),
    );

  const arch = inspection?.architecture ?? options.architecture;
  const canSave = !!inspection?.supported && options.model.trim() !== '' && !saving;

  const budget = info?.memory.budget;
  const backend = options.backend ?? info?.backend ?? 'cpu';
  const pc = computer(info, backend);
  const source = inspection?.supported && sourceOnly(inspection) ? inspection : undefined;
  const language = inspection?.supported && !inspection.image_generation && !source ? inspection : undefined;
  const auto = language ? autoContext(language, options, budget) : 0;
  const context = options.context || auto;
  const memory = inspection?.supported ? estimateMemory(inspection, options, context) : 0;

  const contextOptions: Option<number>[] = language
    ? [
        { value: 0, label: `Automatic · ${formatContext(auto)}` },
        ...language.contexts.map((c) => {
          const bytes = estimateMemory(language, options, c.tokens);
          const fits = !pc.limit || bytes <= pc.limit;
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
  if (creating && language && folderName) {
    return <PackageDialog model={language} source={folderName} backend={backend} info={info} options={options} onStart={onPackage} onBack={() => setCreating(false)} />;
  }

  const setPrecision = (bits: number, expert_bits = options.expert_bits) => {
    set({
      bits, expert_bits,
      expert_group_size: (expert_bits || bits) === 4 ? options.expert_group_size : undefined,
    });
  };
  const devices = backendOptions(info, options.backend);
  const device = devices.length > 1 && (
    <Field label="Runs on" group>
      <Segmented
        label="Runs on"
        value={backend}
        options={devices}
        onChange={(backend) => set(backend === 'cpu'
          ? { backend, bits: inspection?.image_generation ? 0 : options.bits, mtp: undefined, assistant: undefined, expert_cache_mib: undefined }
          : { backend })}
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
          {folderName && (language?.can_pack || language?.package) && (
            <button
              type="button"
              className="btn btn-secondary mr-auto"
              disabled={saving || packageBusy}
              title={packageBusy ? 'Wait for the current operation to finish or pause the download' : undefined}
              onClick={() => language.package
                ? run(() => onPackage({ source: folderName, verify: true }))
                : setCreating(true)}
            >
              {language.package ? <><ShieldCheck /> Verify files</> : <><PackagePlus /> Optimize…</>}
            </button>
          )}
          {onReset && (
            <IconButton
              className={onReset.remove ? 'btn-danger mr-auto' : language?.can_pack || language?.package ? 'btn-ghost' : 'btn-ghost mr-auto'}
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
      <div className="flex flex-col gap-3 [@media(max-height:460px)]:gap-1.5">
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
            hint={<span className="[@media(max-height:460px)]:hidden">
              {architectureName(arch)}{inspection.vision && !inspection.embeddings && ' with vision'}. Apps use this name to pick the model.
            </span>}
          >
            <input className="input" value={options.model} onChange={(e) => set({ model: e.target.value })} spellCheck={false} />
          </Field>
        )}

        {inspection?.supported && inspection.image_generation && (
          <>
            <p className="hint">Generates images from text. Wingman releases the model after each request.</p>
            <ModelAdvice model={inspection} options={options} info={info} bytes={memory} onUse={set} />
            <Advanced>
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
              {folder}
            </Advanced>
          </>
        )}

        {source && (
          <>
            <p className="hint">
              {source.speech_generation && (
                <>Generates multilingual speech with {source.voices?.length ?? 0} preset voices. Voxtral TTS is licensed for noncommercial use.</>
              )}
              {source.transcription && (
                source.streaming_transcription
                  ? 'Transcribes streaming audio or recordings. Language detection is automatic.'
                  : 'Transcribes recordings with automatic language detection or a language you specify.'
              )}
              {source.sample_rate && ` Uses ${source.sample_rate / 1000} kHz mono audio.`}
              {source.embeddings && (
                <>Creates {source.dimensions}-dimensional vectors for text, images{source.audio ? ', video and audio' : ' and video'} at <code>/v1/embeddings</code>.
                  {source.tasks?.length && ` Tasks include ${source.tasks.join(', ')}.`}</>
              )}
              {source.reranking && <>Ranks documents by relevance to a query at <code>/v1/rerank</code>.</>}
            </p>
            <div className="grid gap-4 sm:grid-cols-2">
              {device}
              {idle}
            </div>
            <MemoryUse bytes={memory} pc={pc} />
            {folder}
          </>
        )}

        {language && (
          <>
            {language.decisions && <p className="hint">Scores binary, choice and rating questions about text or JSON at <code>/v1/decisions</code>.</p>}
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Context length">
                <Select value={options.context ?? 0} options={contextOptions} onChange={(v) => set({ context: v })} />
              </Field>
              {idle}
            </div>

            <ModelAdvice model={language} options={options} info={info} bytes={memory} onUse={set} />

            <Advanced>
              {(language.package || language.modelopt_nvfp4) && <StoredWeights model={language} />}
              {language.bits.length > 1 && (
                <Field label={language.experts4 ? 'Dense weights' : 'Weights'} hint={language.experts4 ? undefined : weightsHint(options.bits, arch)} group>
                  <Segmented
                    label={language.experts4 ? 'Dense weights' : 'Weights'}
                    value={options.bits}
                    options={language.bits.map((b) => ({ value: b, label: weightsLabel(b, arch) }))}
                    onChange={(bits) => setPrecision(bits)}
                  />
                </Field>
              )}
              {language.experts4 && (
                <Field label="Routed experts" hint="Keep the experts smaller while using higher precision in the dense layers." group>
                  <Segmented label="Routed experts" value={options.expert_bits ?? 0}
                    options={[{ value: 0, label: 'Match dense' }, { value: 4, label: '4-bit' }, { value: 8, label: '8-bit' }]}
                    onChange={(bits) => setPrecision(options.bits, bits)} />
                </Field>
              )}
              {!!language.group_savings && (options.expert_bits || options.bits) === 4 && (
                <Field label="Expert group size" hint={`Groups of 64 save about ${formatBytes(language.group_savings)} of memory. Changing groups creates a separate weight cache.`} group>
                  <Segmented label="Expert group size" value={options.expert_group_size || 32}
                    options={[{ value: 32, label: '32 · finer' }, { value: 64, label: '64 · smaller' }]}
                    onChange={(expert_group_size) => set({ expert_group_size })} />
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

              {language.routed && backend !== 'cpu' && (
                <Field label="GPU expert cache" hint={
                  options.expert_cache_mib
                    ? 'Wingman loads experts on demand. This can slow generation. Memory estimates still count all weights.'
                    : 'Limit GPU memory for experts when the model is too large to keep on the GPU.'
                }>
                  <Select value={options.expert_cache_mib ?? 0} options={expertCacheChoices(options.expert_cache_mib)}
                    onChange={(expert_cache_mib) => set({ expert_cache_mib })} />
                </Field>
              )}
              {backend !== 'cpu' && (language.predictor || language.assistant) && (
                <SwitchField
                  label={language.assistant ? 'DFlash-2 speculative decoding' : 'Speculative decoding'}
                  hint={
                    language.predictor
                      ? `Drafts several tokens at once with the ${arch === 'inkling2_loop' ? 'DSpark predictor' : 'built-in predictor'}. GPU only.`
                      : `Checks up to seven proposals per step with the matching assistant${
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

function StoredWeights({ model }: { model: Inspection }) {
  const p = model.package;
  const table = p?.table || (model.modelopt_nvfp4 && model.table_bytes ? 'fp8' : '');
  return (
    <div className="card flex flex-col gap-1 px-3 py-2 text-xs">
      <div className="flex flex-wrap items-baseline justify-between gap-1">
        <strong className="font-semibold">{p ? 'Wingman package' : 'NVIDIA Model Optimizer'}</strong>
        <span className="text-fg-muted">{storedLayout(model)}</span>
      </div>
      <span className="hint">
        {formatBytes(model.weight_bytes[0])} decoder
        {!!p?.expert_group_size && ` · Groups of ${p.expert_group_size}`}
        {table && ` · ${formatBytes(model.table_bytes)} ${table.toUpperCase()} table on disk`}
      </span>
      {!!p?.int8_groups?.length && <span className="hint">INT8 layers · {p.int8_groups.join(', ')}</span>}
      {p && <span className="hint selectable truncate" title={p.revision || p.source}>From {p.source}{p.revision && ` · ${p.revision.slice(0, 10)}`}</span>}
    </div>
  );
}
