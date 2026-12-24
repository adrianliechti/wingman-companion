import { useEffect, useMemo, useRef, useState } from 'react';
import { CheckCircle2, CircleAlert, PackagePlus, X } from 'lucide-react';
import { api, type Info, type Inspection, type LocalOptions, type PackageAction, type PackageJob, type PackPlan, type PackRequest } from '../api';
import { formatBytes, formatContext } from '../format';
import { makePlan, packageActive, presets, type Preset } from '../packaging';
import { computer, copySettings, precision, suggest } from '../recommend';
import { Advice } from './ModelAdvice';
import { Advanced, Dialog, ErrorText, Field, IconButton, Segmented, Select, Spinner } from './ui';

// Jobs belong to the daemon. Reconnect when Settings opens, even if the
// window that started the conversion has closed.
export function usePackages() {
  const [job, setJob] = useState<PackageJob>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const active = packageActive(job);
  const generation = useRef(0);

  useEffect(() => {
    if (busy) return;
    let timer: number;
    const epoch = ++generation.current;
    const refresh = async () => {
      try {
        const status = await api.packageStatus();
        if (generation.current !== epoch) return;
        setError(undefined);
        setJob(status);
        if (packageActive(status)) timer = window.setTimeout(refresh, 750);
      } catch (e) {
        if (generation.current !== epoch) return;
        setError((e as Error).message);
        timer = window.setTimeout(refresh, 3000);
      }
    };
    refresh();
    return () => {
      generation.current++;
      window.clearTimeout(timer);
    };
  }, [busy, job?.id, job?.state]);

  const run = async (action: () => Promise<PackageJob>) => {
    generation.current++;
    setBusy(true);
    try {
      setJob(await action());
      setError(undefined);
    } finally {
      setBusy(false);
    }
  };
  const start = (action: PackageAction) => run(() => api.startPackage(action));
  const cancel = (id: string) => run(() => api.cancelPackage(id)).catch((e) => setError(e.message));
  return { job, active, busy, start, cancel, error };
}

const states = {
  '': '', preparing: 'Preparing copy', waiting: 'Waiting for memory', calibrating: 'Calibrating weights',
  writing: 'Writing weights', verifying: 'Verifying files', cancelling: 'Cancelling',
  cancelled: 'Cancelled', failed: 'Operation failed', complete: 'Copy ready',
};

export function PackageProgress({ jobs }: { jobs: ReturnType<typeof usePackages> }) {
  const { job, active, busy, cancel, error } = jobs;
  if (!job?.id) return <ErrorText>{error}</ErrorText>;
  const failed = job.state === 'failed';
  const message = job.verify && job.state === 'complete' ? 'Verified' : states[job.state];
  const done = job.written ?? 0;
  return (
    <div className="card flex flex-col gap-1.5 px-3 py-2" role="status">
      <div className="flex items-center gap-2">
        {active ? <Spinner /> : failed ? <CircleAlert className="size-4 text-danger" /> :
          job.state === 'complete' && <CheckCircle2 className="size-4 text-success" />}
        <div className="min-w-0 flex-1 truncate text-xs" title={job.name}>
          <strong className="font-semibold">{message}</strong> · {job.name}
        </div>
        <span className="tabular text-xs text-fg-muted">
          {job.state === 'writing' && job.total ? `${Math.floor(done * 100 / job.total)}%` : formatBytes(job.output_bytes)}
        </span>
        {active ? (
          <button type="button" className="btn btn-secondary" disabled={busy || job.state === 'cancelling'} onClick={() => cancel(job.id)}>
            Cancel
          </button>
        ) : (
          <IconButton label="Dismiss" className="btn-ghost size-6" disabled={busy} onClick={() => cancel(job.id)}><X /></IconButton>
        )}
      </div>
      {active && (
        <progress aria-label={message} className="h-1 w-full accent-accent"
          value={job.state === 'writing' ? done : undefined} max={job.total || 1} />
      )}
      <ErrorText>{job.error || error}</ErrorText>
    </div>
  );
}

const mib = 1024 * 1024;

function usePlan(request?: PackRequest) {
  const [result, setResult] = useState<{ request: PackRequest; plan?: PackPlan; error?: string }>();
  useEffect(() => {
    if (!request) return;
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      api.previewPackage(request, controller.signal)
        .then((plan) => setResult({ request, plan }))
        .catch((e) => { if (!controller.signal.aborted) setResult({ request, error: e.message }); });
    }, 200);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [request]);
  // Never enable Create using an estimate for different settings.
  return result?.request === request ? result : undefined;
}

export function PackageDialog({
  model,
  source,
  options,
  info,
  backend,
  onStart,
  onBack,
}: {
  model: Inspection;
  source: string;
  options: LocalOptions;
  info?: Info;
  backend: string;
  onStart: (action: PackageAction) => Promise<void>;
  onBack: () => void;
}) {
  const choices = presets(model);
  const pc = computer(info, backend);
  // Only the decoder layout and table are baked into the new folder.
  const suggestion = suggest(model, { ...options, backend, mtp: false, assistant: undefined }, info);
  const [diskLimited, setDiskLimited] = useState(false);
  const defaults = diskLimited ? { preset: 'compact' as const, group: 64 }
    : suggestion ? copySettings(suggestion) : { preset: choices[0].value, group: 64 };
  const [name, setName] = useState(`${model.suggested_model}-packed`);
  const [preset, setPreset] = useState<Preset>(defaults.preset);
  const [table, setTable] = useState<PackRequest['table']>('int4');
  const [group, setGroup] = useState(defaults.group);
  const [text, setText] = useState('');
  const [limit, setLimit] = useState<string>();
  const [starting, setStarting] = useState(false);
  const [error, setError] = useState<string>();
  const request = useMemo(
    () => makePlan(model, source, name, preset, group, table, backend),
    [model, source, name, preset, group, table, backend],
  );
  const result = usePlan(request);
  const plan = result?.plan;
  const auto = preset === 'auto';
  const min = plan ? Math.ceil(plan.weight_bytes / mib) : 0;
  const high = plan?.reference_bytes ? Math.ceil(plan.reference_bytes / mib) : 0;
  const budget = limit ?? (plan ? String(Math.round(min + (high - min) / 4)) : '');
  const textBytes = new TextEncoder().encode(text).length;
  const badBudget = auto && (!Number.isSafeInteger(+budget) || +budget < min || +budget >= 2 ** 43);
  const badCalibration = auto && (!text.trim() || textBytes > 65536 || badBudget);
  const full = !!plan && plan.free_bytes >= 0 && plan.output_bytes > plan.free_bytes;
  // Only try another metadata preview when there is an actual shortfall.
  // Never guess the file size from the decoder or change precision silently.
  const compact = useMemo(() => {
    if (!full || (preset === 'compact' && (!request.expert_bits || group === 64) && (!request.table || table === 'int4'))) return;
    return makePlan(model, source, name, 'compact', 64, 'int4', backend);
  }, [full, model, source, name, preset, request, group, table, backend]);
  const smaller = usePlan(compact)?.plan;
  const canShrink = smaller && smaller.free_bytes >= smaller.output_bytes;
  const uncertain = plan?.max_output_bytes && plan.free_bytes >= 0 && plan.max_output_bytes > plan.free_bytes;
  const disabled = !plan || full || badCalibration || starting;
  const lossy = preset !== 'source' || (request.table && request.table !== 'bf16');
  const selected = preset === defaults.preset && (!request.expert_bits || group === defaults.group) && (!request.table || table === 'int4');
  const useSettings = () => {
    // Keep a known-too-large layout out of the suggestions for this copy.
    if (canShrink && selected) setDiskLimited(true);
    setPreset(canShrink ? 'compact' : defaults.preset);
    setGroup(canShrink ? 64 : defaults.group);
    setTable('int4');
    setError(undefined);
  };
  const label = preset === 'balanced' ? 'Balanced INT4 and INT8' : auto ? 'Calibrated precision' : precision(model, request);
  const suggested = selected && suggestion && suggestion.fit !== 'over';
  const title = full ? 'More disk space needed' : selected && diskLimited ? 'Smaller copy for the available space'
    : suggested ? `Suggested for ${pc.name}` : selected ? 'Starting settings' : 'Custom settings';
  const canReset = !selected && suggestion && suggestion.fit !== 'over';
  const tokens = suggestion?.tokens;
  const kvBits = suggestion?.tuning.kv_bits ?? 32;
  const kv = model.contexts.find((c) => c.tokens >= (tokens || 0))?.kv_bytes[kvBits];
  const memory = plan && kv ? plan.weight_bytes + kv : 0;
  const over = pc.limit > 0 && ((plan?.reference_bytes ?? 0) > pc.limit || memory > pc.limit);
  const hint = () => {
    if (full) return canShrink ? 'The smallest 4-bit copy fits on disk.' : 'Free space in the models folder or select a smaller layout.';
    if (pc.issue) return pc.issue;
    if (auto) return over ? `The calibration reference exceeds the ${formatBytes(pc.limit)} ${pc.label}.`
      : 'Calibration measures which layers benefit from higher precision.';
    if (result?.error || plan && !memory) return 'Choose the context and KV cache after creating the copy.';
    if (!memory || !tokens) return 'Estimating memory with the context cache.';
    const context = `${formatContext(tokens)} context` + (kvBits !== 32 ? ` with ${kvBits}-bit KV` : '');
    const warning = over ? ' Over budget.' : memory > pc.target ? ' Little room for temporary buffers.' : '';
    return `≈ ${formatBytes(memory)} of ${formatBytes(pc.limit)} at ${context}.${warning}`;
  };

  const start = async () => {
    if (disabled) return;
    setError(undefined);
    setStarting(true);
    try {
      await onStart(auto ? { ...request, calibration: text, budget_mib: +budget } : request);
    } catch (e) {
      setError((e as Error).message);
      setStarting(false);
    }
  };

  return (
    <Dialog
      title="Create optimized copy"
      width="max-w-lg"
      onClose={() => { if (!starting) onBack(); }}
      footer={
        <div className="flex w-full flex-col gap-2">
          <div className="flex min-h-13 flex-col justify-center">
            {plan ? <SpaceEstimate plan={plan} /> : result?.error ? <ErrorText>{result.error}</ErrorText> :
              <div role="status" className="hint flex items-center gap-2"><Spinner /> Estimating size…</div>}
          </div>
          <ErrorText>{error || (full ? `The copy needs ${formatBytes(plan.output_bytes - plan.free_bytes)} more disk space.` : uncertain && 'The calibrated copy may exceed the available space.')}</ErrorText>
          <div className="flex items-center gap-2">
            <p className="hint mr-auto">The original stays in place.{lossy && ' Compression can change answers.'}</p>
            <button type="button" className="btn btn-ghost" onClick={onBack} disabled={starting}>Back</button>
            <button type="button" className="btn btn-primary" onClick={start} disabled={disabled}>
              {starting ? <Spinner /> : <PackagePlus />} Create copy
            </button>
          </div>
        </div>
      }
    >
      <div className="flex flex-col gap-3 [@media(max-height:460px)]:gap-1.5">
        <p className="truncate text-xs text-fg-muted" title={source}>
          <span className="font-medium text-fg">{source}</span> · {formatBytes(model.payload_bytes)} of weights
        </p>
        <Field label="New folder in Models">
          <input className="input" spellCheck={false} autoComplete="off" value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Advice
          title={title}
          warning={full || !!pc.issue || over || memory > pc.target}
          onUse={(full ? canShrink : canReset) ? useSettings : undefined}
          action={canShrink ? `Use ${formatBytes(smaller.output_bytes)} copy` : undefined}
        >
          <span className="text-fg-muted">
            {label}{request.expert_group_size && !selected && ` · groups of ${group}`}{request.table && ` · ${request.table.toUpperCase()} table`}
          </span>
          <span className="hint">{hint()}</span>
        </Advice>
        <Advanced>
          <Field label="Weight precision">
            <Select value={preset} options={choices} onChange={setPreset} />
          </Field>
          {(request.expert_bits === 4 || request.table) && (
            <div className="flex gap-3 [&>*]:min-w-0 [&>*]:flex-1">
              {request.expert_bits === 4 && (
                <Field label="Expert group size" group>
                  <Segmented label="Expert group size" value={group} onChange={setGroup}
                    options={[{ value: 32, label: '32 · finer' }, { value: 64, label: '64 · smaller' }]} />
                </Field>
              )}
              {request.table && (
                <Field label="Lookup table" group>
                  <Segmented label="Lookup table" value={request.table} onChange={setTable}
                    options={[{ value: 'int4', label: 'INT4' }, { value: 'fp8', label: 'FP8' }, { value: 'bf16', label: 'BF16' }]} />
                </Field>
              )}
            </div>
          )}
        </Advanced>
        {auto && (
          <>
            <Field label="Decoder budget (MiB)" hint={plan && `Minimum ${min} MiB. Calibration loads an INT8 reference of ${formatBytes(plan.reference_bytes)} on ${backend === 'cpu' ? 'CPU' : 'GPU'}.`}>
              <input className="input" type="number" min={min} step={1} aria-invalid={badBudget} value={budget} onChange={(e) => setLimit(e.target.value)} />
            </Field>
            <Field label="Sample text" hint="Wingman uses up to 256 tokens locally. Your text is not saved.">
              <textarea className="input h-16 resize-y py-1" value={text} spellCheck={false} onChange={(e) => setText(e.target.value)} />
            </Field>
            <ErrorText>{textBytes > 65536 && 'Use at most 64 KiB of text.'}</ErrorText>
          </>
        )}
      </div>
    </Dialog>
  );
}

function SpaceEstimate({ plan }: { plan: PackPlan }) {
  const upper = plan.max_output_bytes;
  const saved = Math.round(100 * (1 - (upper ?? plan.output_bytes) / plan.source_bytes));
  return (
    <div className="flex flex-col gap-1.5" aria-live="polite">
      <div className="flex items-center justify-between gap-2">
        <span className="font-medium">New copy</span>
        <span className="tabular text-right font-semibold">
          {formatBytes(plan.output_bytes)}{upper && ` – ${formatBytes(upper)}`}
          {saved > 0 && !upper && <span className="ml-2 text-xs font-medium text-success">{saved}% smaller</span>}
        </span>
      </div>
      <div className="h-1 overflow-hidden rounded-full bg-bg-active">
        <div className="h-full bg-fg-muted" style={{ width: `${Math.min(100, 100 * plan.output_bytes / plan.source_bytes)}%` }} />
      </div>
      <div className="hint tabular flex flex-wrap justify-between gap-x-3">
        <span>{formatBytes(plan.weight_bytes)}{upper && ` – ${formatBytes(plan.reference_bytes)}`} decoder</span>
        {!!plan.table_bytes && <span>{formatBytes(plan.table_bytes)} table</span>}
        {plan.free_bytes >= 0 && <span>{formatBytes(plan.free_bytes) || '0 B'} free</span>}
      </div>
    </div>
  );
}
