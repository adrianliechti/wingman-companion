import { useId, useLayoutEffect, useRef, useState } from 'react';
import {
  ArrowRight, AudioLines, Captions, Check, ChevronRight, GitFork, HardDrive, Image, ListChecks,
  ListOrdered, MessagesSquare, Mic, ScanSearch, SlidersHorizontal,
} from 'lucide-react';
import type { Info, ModelState, Provider } from '../api';
import { effectiveContext, estimateMemory, formatBytes, formatContext } from '../format';
import { cached, installed, remaining, versionFor, type Family, type Version } from '../library';
import type { Live } from '../live';
import { storedLayout } from '../packaging';
import { computer } from '../recommend';
import { RemoveButton, Transfer, type Downloads } from './Downloads';
import { ErrorText, MemoryEstimate, Segmented, Select, Toggle } from './ui';

const tasks = {
  generate: { label: 'Chat and vision', icon: MessagesSquare, color: 'bg-info/10 text-info' },
  speech: { label: 'Text to speech', icon: AudioLines, color: 'bg-violet-500/10 text-violet-600 dark:text-violet-400' },
  transcribe: { label: 'Speech to text', icon: Mic, color: 'bg-violet-500/10 text-violet-600 dark:text-violet-400' },
  image: { label: 'Image generation', icon: Image, color: 'bg-warning/10 text-amber-700 dark:text-amber-400' },
  embed: { label: 'Embeddings', icon: ScanSearch, color: 'bg-success/10 text-success' },
  rerank: { label: 'Reranking', icon: ListOrdered, color: 'bg-success/10 text-success' },
  decide: { label: 'Decisions', icon: ListChecks, color: 'bg-success/10 text-success' },
};

const stateNames: Record<ModelState, string> = {
  unloaded: 'Not loaded', loading: 'Loading', ready: 'Loaded', unloading: 'Unloading', error: 'Failed to load',
};

function subtitle(family: Family, version: Version) {
  const { found, options, provider, download, helper, label } = version;
  if (provider?.disabled) return 'Disabled in settings file';
  if (found?.error || (found && !found.supported)) return 'Not supported';
  if (found && !provider && !found.served) return 'Name already in use';
  const task = family.task === 'generate' && (found ? !found.vision : family.name === 'Inkling 2 Mini')
    ? 'Chat' : tasks[family.task].label;
  const speed = options?.assistant ? 'DFlash-2' : options?.mtp ? found?.architecture === 'inkling2_loop' ? 'DSpark' : 'MTP' : '';
  const detail = found?.package ? storedLayout(found) : label;
  const status = [download, helper].find((m) => m && ['downloading', 'failed', 'paused'].includes(m.state))?.state;
  const transfer = status === 'downloading' ? 'Installing…' : status === 'failed' ? 'Download failed' : status === 'paused' ? 'Paused' : '';
  const alias = provider && options?.model !== found?.suggested_model && options?.model !== family.name ? options?.model : '';
  return [detail, speed || task, transfer || alias].filter(Boolean).join(' · ');
}

interface ModelRowProps {
  info?: Info;
  free?: number;
  live: Live;
  downloads: Downloads;
  family: Family;
  selected?: string;
  expanded: boolean;
  onExpand: () => void;
  onSelect: (id: string) => void;
  onEdit: (version: Version) => void;
  onSave: (p: Provider) => Promise<void>;
}

export function ModelRow(props: ModelRowProps) {
  const { family, selected, info, live, expanded, onExpand, onSelect } = props;
  const id = useId();
  const row = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (expanded) row.current?.scrollIntoView({ block: 'nearest' });
  }, [expanded, selected]);
  const version = versionFor(family, selected);
  const { options, found, download } = version;
  const local = installed(version);
  const inLibrary = family.versions.some(installed);
  const { color, icon } = tasks[family.task];
  const Icon = family.name.startsWith('Whisper') ? Captions : icon;
  const device = computer(info, options?.backend || info?.backend || 'cpu');
  const status = options && live.models.find((m) => m.model === options.model && m.path === options.path);
  const state = status?.state;
  const tokens = found?.supported && options ? effectiveContext(found, options, info?.memory.budget) : 0;
  const memory = status?.memory_bytes || (found?.supported && options ? estimateMemory(found, options, tokens) : 0);
  const versions = family.versions.map((v) => ({ value: v.id, label: v.label || v.id }));
  const Picker = versions.length > 2 ? Select : Segmented;

  return (
    <div ref={row}>
      <button type="button" aria-expanded={expanded} aria-controls={expanded ? id : undefined}
        onClick={onExpand} className="flex min-h-14 w-full items-center gap-2.5 px-3.5 py-2 text-left hover:bg-bg-hover/50 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus">
        <span className={`grid size-8 shrink-0 place-items-center rounded-[10px] ${color}`}><Icon className="size-4" /></span>
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex items-center gap-1.5">
            <span className="truncate font-medium" title={family.name}>{family.name}</span>
            {state && state !== 'unloaded' && !version.provider?.disabled && (
              <span className="dot" data-state={state} title={stateNames[state]} aria-label={stateNames[state]} />
            )}
          </span>
          <span className="hint truncate">{subtitle(family, version)}</span>
        </span>
        {local ? (
          <MemoryEstimate bytes={memory} budget={device.limit} target={device.target} />
        ) : cached(download) ? (
          <span className="flex items-center gap-1 text-xs text-success"><HardDrive className="size-3.5" />Cached</span>
        ) : download && (
          <span className="tabular text-xs">{inLibrary ? 'Not installed' : formatBytes(remaining(download)) || 'Ready to verify'}</span>
        )}
        <ChevronRight className={`size-3.5 shrink-0 text-fg-dim ${expanded ? 'rotate-90' : ''}`} />
      </button>
      {expanded && (
        <div id={id} className="flex flex-col gap-3 border-t border-border-subtle bg-bg-surface px-3.5 py-3 @min-[460px]:pl-14">
          {versions.length > 1 && (
            <div className="flex items-center justify-between gap-2">
              <span>Version</span>
              <div className="w-36">
                <Picker label={`${family.name} version`} value={version.id} options={versions} onChange={onSelect} />
              </div>
            </div>
          )}
          <VersionDetails key={version.id} {...props} version={version} tokens={tokens} />
        </div>
      )}
    </div>
  );
}

function VersionDetails({ version, info, free, tokens, downloads, onEdit, onSave }: ModelRowProps & { version: Version; tokens: number }) {
  const { download, found, provider, options, helper } = version;
  const local = installed(version);
  const weights = info?.backend === 'cpu' ? download?.weight_bytes : download?.gpu_weight_bytes || download?.weight_bytes;
  const pc = computer(info, info?.backend || 'cpu');
  const tight = !!weights && !!pc.limit && weights > pc.target;
  const extras = [tokens && formatContext(tokens) + ' context', found?.dimensions && found.dimensions + ' dimensions',
    found?.voices?.length && found.voices.length + ' voices', found?.package && 'Package', found?.streaming_transcription && 'Streaming'];
  return (
    <>
      <div className="flex flex-col gap-0.5">
        <span className="hint selectable break-all font-mono">{options?.model || download?.repo || version.id}</span>
        {local && extras.some(Boolean) && <span className="hint">{extras.filter(Boolean).join(' · ')}</span>}
        {!local && weights && (
          <span className={`hint ${tight ? 'text-warning' : ''}`}>
            Weights need about {formatBytes(weights)} of memory.{tight && (weights > pc.limit
              ? ' Above the current limit.' : ' Little room for additional buffers.')}
          </span>
        )}
        {download?.task === 'speech' && <span className="hint">Noncommercial use only · CC BY-NC 4.0</span>}
        {download?.state === 'external' && <span className="hint">Manage this folder or link on disk.</span>}
        {found && !provider && found.supported && !found.served && <p className="hint">Open settings to choose a unique name.</p>}
        <ErrorText>{found?.error || (found && !found.supported && (found.reason || 'Unsupported model folder.'))}</ErrorText>
      </div>
      {(helper || found?.assistant) && (
        <Assistant version={version} downloads={downloads} free={free} onSave={onSave} />
      )}
      {local ? (
        <div className="flex flex-wrap items-center gap-2 border-t border-border-subtle pt-2">
          <span className="mr-auto flex items-center gap-1 text-xs text-success">
            {download?.state === 'installed' && <><Check className="size-3.5" />Installed</>}
          </span>
          {download?.state === 'installed' && <RemoveButton model={download} downloads={downloads} />}
          {options && (found?.supported || provider) && (
            <button type="button" className="btn btn-secondary" onClick={() => onEdit(version)}>
              <SlidersHorizontal />Settings…
            </button>
          )}
        </div>
      ) : download && <Transfer model={download} downloads={downloads} free={free} />}
    </>
  );
}

function Assistant({ version, downloads, free, onSave }: Pick<ModelRowProps, 'downloads' | 'free' | 'onSave'> & { version: Version }) {
  const { options, provider, found, helper } = version;
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const gpu = options?.backend === 'metal' || options?.backend === 'cuda';
  const available = found?.supported && found.assistant && gpu && options;
  const toggle = async (on: boolean) => {
    if (!available) return;
    setBusy(true);
    setError(undefined);
    try {
      await onSave({
        ...(provider ?? { id: '', type: 'local' }),
        local: { ...options, assistant: on ? found.assistant : undefined },
      });
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  let hint = 'Install this version first to add its optional DFlash-2 helper.';
  if (available) hint = `DFlash-2 · +${formatBytes(found.assistant_bytes)} memory`;
  else if (!installed(version) && helper?.state === 'installed') hint = 'The DFlash-2 helper is already installed. Install this version to use it.';
  else if (options && !gpu) hint = 'DFlash-2 needs a Metal or CUDA GPU.';
  else if (helper?.state === 'external' || helper?.state === 'installed') hint = 'No compatible DFlash-2 helper found for this version.';
  else if (options) hint = provider ? 'Install the matching DFlash-2 helper, then turn it on here.'
    : 'Optional DFlash-2 helper. Enabled by default when it fits on your GPU.';

  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between gap-2">
        <div>
          <p className="font-medium">Faster generation</p>
          <p className="hint">{hint}</p>
        </div>
        {available && (
          <Toggle label="Faster generation" disabled={busy || downloads.busy || provider?.disabled || (!provider && !found.served)}
            checked={!!options.assistant} onChange={toggle} />
        )}
      </div>
      <ErrorText>{error}</ErrorText>
      <p className="hint">The helper suggests several tokens at once. Muse checks them together and chooses what to keep.</p>
      <div className="flex flex-wrap items-start justify-between gap-x-2">
        <details className="py-1 text-xs">
          <summary className="cursor-pointer">How it works</summary>
          <div className="mt-2 flex flex-wrap items-center gap-2">
            The sky <ArrowRight className="size-3.5" />
            <span className="badge bg-success/10 text-success">is</span><GitFork className="size-3.5 rotate-90" />
            <span className="grid grid-cols-[auto_1fr] items-center gap-x-2 gap-y-1 text-fg-dim">
              <span className="badge bg-success/10 text-success">blue</span> Kept by Muse
              <s className="badge bg-bg-elevated">gray</s> Discarded
            </span>
          </div>
        </details>
        {helper?.state === 'installed' && <RemoveButton model={helper} downloads={downloads} />}
      </div>
      {helper && !['blocked', 'external', 'installed'].includes(helper.state) && installed(version) &&
        <Transfer model={helper} downloads={downloads} free={free} />}
    </div>
  );
}
