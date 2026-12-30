import { useEffect, useState } from 'react';
import { Download, HardDrive, Pause, Play, RotateCw } from 'lucide-react';
import { api, type DiscoveredList, type DownloadModel } from '../api';
import { formatBytes } from '../format';
import { cached, remaining, type Section } from '../library';
import { Dialog, ErrorText, Spinner } from './ui';

export function percent(model: DownloadModel) {
  return Math.floor((model.bytes / model.size) * 100);
}

// The daemon keeps transfers running across view and window changes.
export function useDownloads(section: Section, discovered: DiscoveredList | undefined, packaging: boolean) {
  const [confirming, setConfirming] = useState<DownloadModel>();
  const [recent, setRecent] = useState<string>();
  const [models, setModels] = useState<DownloadModel[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [loadError, setLoadError] = useState<string>();
  const active = models.find((m) => m.state === 'downloading');

  useEffect(() => {
    if (active) setRecent(active.id);
  }, [active?.id]);

  useEffect(() => {
    if (busy) return;
    let cancelled = false;
    let timer: number;
    const refresh = async () => {
      try {
        const list = await api.downloads();
        if (cancelled) return;
        setLoadError(undefined);
        setModels(list);
        if (list.some((m) => m.state === 'downloading')) timer = window.setTimeout(refresh, 700);
      } catch (e) {
        if (cancelled) return;
        setLoadError((e as Error).message);
        timer = window.setTimeout(refresh, 3000);
      }
    };
    refresh();
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [section, discovered, busy, active?.id]);

  const run = async (action: () => Promise<DownloadModel[]>) => {
    setError(undefined);
    setBusy(true);
    try {
      setModels(await action());
    } finally {
      setBusy(false);
    }
  };

  const toggle = (model: DownloadModel) => {
    setRecent(model.id);
    return run(() => api.download(model.id, model.state === 'downloading')).catch((e) => setError(e.message));
  };
  const remove = (id: string) => run(() => api.removeDownload(id));
  const latest = models.find((m) => recent === undefined
    ? m.state === 'paused' || m.state === 'failed'
    : m.id === recent && ['installed', 'paused', 'failed'].includes(m.state));
  return {
    models, active, busy, packaging, locked: busy || !!active || packaging, error: error ?? loadError,
    toggle, remove, confirming, setConfirming, latest, dismiss: () => setRecent(''),
  };
}

export type Downloads = ReturnType<typeof useDownloads>;

export function Transfer({ model, downloads, free }: { model: DownloadModel; downloads: Downloads; free?: number }) {
  const { busy, locked, toggle } = downloads;
  const running = model.state === 'downloading';
  const left = remaining(model);
  const offline = model.offline && left > 0 && !running;
  const lowDisk = free !== undefined && free >= 0 && left > free && !offline && !running;
  const action = running ? 'Pause' : model.state === 'paused' ? 'Resume' : model.state === 'failed' ? 'Retry'
    : cached(model) ? 'Install from cache' : 'Download';
  const Icon = { Pause, Resume: Play, Retry: RotateCw, Download, 'Install from cache': HardDrive }[action];
  const progress = model.bytes > 0 || running;
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="hint tabular">
          {progress ? `${formatBytes(model.bytes) || '0 B'} of ${formatBytes(model.size)}` : formatBytes(model.size)}
          {running ? (percent(model) === 100 || cached(model) ? ' · Verifying…' : ` · ${percent(model)}%`)
            : cached(model) ? ' · Cached' : model.cached_bytes ? ` · ${formatBytes(model.cached_bytes)} cached` : ''}
        </span>
        <button type="button" className={running ? 'btn btn-secondary' : 'btn btn-primary'}
          disabled={busy || offline || model.state === 'blocked' || (locked && !running)}
          aria-label={`${action} ${model.id}`} onClick={() => toggle(model)}>
          <Icon />{offline ? 'Unavailable offline' : action}
        </button>
      </div>
      {progress && <progress className="h-1 w-full accent-accent" aria-label={model.id} value={model.bytes} max={model.size} />}
      {lowDisk && <p className="hint text-warning">Needs {formatBytes(left - free)} more disk space to download.</p>}
      <ErrorText>{model.error}</ErrorText>
    </div>
  );
}

export function RemoveButton({ model, downloads }: { model: DownloadModel; downloads: Downloads }) {
  return (
    <button type="button" className="btn btn-ghost h-6 px-1 text-xs not-disabled:hover:text-danger"
      aria-haspopup="dialog" aria-label={`Move ${model.id} to Trash`} disabled={downloads.locked}
      onClick={() => downloads.setConfirming(model)}>
      {model.task === 'assistant' ? 'Remove helper…' : 'Remove…'}
    </button>
  );
}

export function RemoveDownloadDialog({ folder, downloads }: { folder: string; downloads: Downloads }) {
  const { confirming, setConfirming, models, busy, locked, remove } = downloads;
  const [removeError, setRemoveError] = useState<string>();
  if (!confirming) return null;

  const confirmRemoval = async () => {
    if (!confirming || busy) return;
    setRemoveError(undefined);
    try {
      await remove(confirming.id);
      setConfirming(undefined);
    } catch (e) {
      setRemoveError((e as Error).message);
    }
  };

  return (
    <Dialog
      title="Move to Trash?"
      width="max-w-sm"
      onClose={() => { if (!busy) setConfirming(undefined); }}
      footer={
        <>
          <button className="btn btn-secondary" disabled={busy} onClick={() => setConfirming(undefined)}>
            Cancel
          </button>
          <button
            className="btn bg-danger text-white not-disabled:hover:opacity-90 dark:text-bg"
            disabled={locked || !models.some((m) => m.id === confirming.id && m.state === 'installed')}
            onClick={confirmRemoval}
          >
            {busy && <Spinner />}Move to Trash
          </button>
        </>
      }
    >
      <div className="flex flex-col gap-2">
        <div className="flex items-baseline gap-2">
          <strong className="min-w-0 break-all font-semibold">{confirming.id}</strong>
          <span className="tabular shrink-0 text-xs text-fg-muted">{formatBytes(confirming.size)}</span>
        </div>
        {folder && (
          <span className="selectable break-all font-mono text-xs text-fg-dim">
            {folder}{folder.includes('\\') ? '\\' : '/'}{confirming.id}
          </span>
        )}
        <p className="text-fg-muted">
          {confirming.task === 'assistant'
            ? 'Wingman will turn off speculative decoding for models using this assistant.'
            : 'Wingman will also remove any custom settings for this model.'}
          {models.some((m) => m.id === confirming.id + '-assistant' && m.state === 'installed') && ' Its helper will stay installed.'}
        </p>
        <p className="hint">Shared files stay in the Hugging Face cache. Moving this model to Trash may leave disk usage unchanged.</p>
        {removeError && <div role="alert"><ErrorText>{removeError}</ErrorText></div>}
      </div>
    </Dialog>
  );
}
