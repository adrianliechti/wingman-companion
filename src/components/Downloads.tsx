import { useEffect, useState } from 'react';
import { Download, Folder, Pause, Play, RotateCw, Trash2 } from 'lucide-react';
import { api, type DownloadModel, type Info } from '../api';
import { formatBytes } from '../format';
import { computer } from '../recommend';
import { Dialog, ErrorText, IconButton, Spinner } from './ui';

const sections = ['Chat and vision', 'NVIDIA NVFP4', 'Image generation', 'Speech', 'Muse assistants'];
const speech: Record<string, string> = {
  'chatterbox-turbo': 'Text to speech',
  'whisper-large-v3-turbo': 'Speech to text',
};

function section({ id, repo }: DownloadModel) {
  if (repo.startsWith('nvidia/')) return 'NVIDIA NVFP4';
  if (id.endsWith('-assistant')) return 'Muse assistants';
  if (speech[id]) return 'Speech';
  return id.startsWith('Qwen-Image-') ? 'Image generation' : 'Chat and vision';
}

function percent(model: DownloadModel) {
  return Math.floor((model.bytes / model.size) * 100);
}

// Keep the active transfer visible in Models after the dialog closes.
export function useDownloads(open: boolean) {
  const [models, setModels] = useState<DownloadModel[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [loadError, setLoadError] = useState<string>();
  const active = models.find((m) => m.state === 'downloading');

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
        if (open || active) timer = window.setTimeout(refresh, 3000);
      }
    };
    refresh();
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [open, busy, active?.id]);

  const run = async (action: () => Promise<DownloadModel[]>) => {
    setError(undefined);
    setBusy(true);
    try {
      setModels(await action());
    } finally {
      setBusy(false);
    }
  };

  const toggle = (model: DownloadModel) =>
    run(() => api.download(model.id, model.state === 'downloading')).catch((e) => setError(e.message));
  const remove = (id: string) => run(() => api.removeDownload(id));
  return { models, active, progress: active && `${percent(active)}%`, busy, error: error ?? loadError, toggle, remove };
}

export function DownloadList({ folder, downloads, packaging, info, free }: {
  folder: string;
  downloads: ReturnType<typeof useDownloads>;
  packaging: boolean;
  info?: Info;
  free?: number;
}) {
  const { models, active, busy, error, toggle, remove } = downloads;
  const pc = computer(info, info?.backend || 'cpu');
  const [confirming, setConfirming] = useState<DownloadModel>();
  const [removeError, setRemoveError] = useState<string>();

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
    <div className="flex flex-col gap-2">
      <div className="flex flex-col gap-1">
        <p className="flex flex-wrap items-center justify-between gap-x-2 text-xs font-medium">
          <span>{pc.name} · {pc.limit ? `${formatBytes(pc.limit)} ${pc.label}` : pc.issue}</span>
          {free !== undefined && free >= 0 && <span>{formatBytes(free) || '0 B'} free on disk</span>}
        </p>
        <p className="hint">Weights show the smallest estimated memory use. Context and buffers need more.</p>
        {packaging && <p className="hint">You can download models once the package operation finishes.</p>}
        <span className="hint selectable block truncate font-mono" title={folder}>{folder}</span>
      </div>
      <ErrorText>{error}</ErrorText>
      {!models.length && !error && <Spinner />}
      {sections.map((group) => {
        const items = models.filter((m) => section(m) === group);
        if (!items.length) return null;
        return (
          <section key={group} className="flex flex-col gap-1">
            <div className="flex items-baseline gap-2 pr-10">
              <h3 className="flex-1 font-semibold">{group}</h3>
              <span className="hint w-24 text-right">Weights</span>
              <span className="hint w-18 text-right">Download</span>
            </div>
            {items.some((m) => m.state === 'blocked') && <span className="hint">Requires the matching Muse model</span>}
            {group === 'NVIDIA NVFP4' && <p className="hint">Ready to run with fixed weights.</p>}
            <div className="card row-list overflow-hidden">
              {items.map((m) => {
                const running = m.state === 'downloading';
                const partial = m.bytes > 0 && m.state !== 'installed';
                const blocked = m.state === 'blocked';
                const weights = info?.backend === 'cpu' ? m.weight_bytes : m.gpu_weight_bytes || m.weight_bytes;
                const tight = !!weights && !!pc.limit && weights > pc.target;
                const over = tight && weights > pc.limit;
                const lowDisk = free !== undefined && free >= 0 && m.size - m.bytes > free && m.state !== 'external' && !running;
                const action = running ? 'Pause' : m.state === 'paused' ? 'Resume' : m.state === 'failed' ? 'Retry' : 'Download';
                const Icon = { Pause, Resume: Play, Retry: RotateCw, Download }[action];
                return (
                  <div className="flex flex-col gap-1 pr-1.5 pl-3 py-0.5" key={m.id}>
                    <div className="flex items-center gap-2">
                      <span className="min-w-0 flex-1 truncate font-medium" title={m.repo}>
                        {m.id}
                        {speech[m.id] && <span className="hint font-normal"> · {speech[m.id]}</span>}
                      </span>
                      <span className={`tabular w-24 shrink-0 text-right text-xs ${tight ? 'text-warning' : 'text-fg-dim'}`}>
                        {tight && <strong className="font-medium">{over ? 'Over' : 'Tight'} · </strong>}
                        {m.id.endsWith('-assistant') && '+'}{formatBytes(weights) || '—'}
                      </span>
                      <span className={`tabular w-18 shrink-0 text-right text-xs ${lowDisk ? 'text-warning' : 'text-fg-dim'}`}>
                        {formatBytes(m.size)}
                      </span>
                      {m.state === 'external' ? (
                        <span
                          role="img"
                          aria-label={`${m.id} existing folder`}
                          title="This folder differs from the download or is a link. Manage it on disk."
                          className="grid size-6 place-items-center text-fg-dim"
                        >
                          <Folder className="size-3.5" />
                        </span>
                      ) : m.state === 'installed' ? (
                        <IconButton
                          className="btn-ghost size-6 not-disabled:hover:text-danger"
                          label={`Move ${m.id} to Trash`}
                          aria-haspopup="dialog"
                          disabled={busy || !!active || packaging}
                          onClick={() => {
                            setRemoveError(undefined);
                            setConfirming(m);
                          }}
                        >
                          <Trash2 />
                        </IconButton>
                      ) : (
                        <IconButton
                          className="btn-ghost size-6"
                          label={`${action} ${m.id}`}
                          title={blocked ? 'Install the matching Muse model first' : undefined}
                          disabled={busy || blocked || ((packaging || !!active) && !running)}
                          onClick={() => toggle(m)}
                        >
                          <Icon />
                        </IconButton>
                      )}
                    </div>
                    {lowDisk && <p className="hint text-warning">Needs {formatBytes(m.size - m.bytes - free)} more disk space to download.</p>}
                    {(partial || running) && (
                      <>
                        <span className="hint tabular">{formatBytes(m.bytes) || '0 B'} of {formatBytes(m.size)}
                          {running && (percent(m) === 100 ? ' · Verifying…' : ` · ${percent(m)}%`)}
                        </span>
                        <progress className="mb-1 h-1 w-full accent-accent" aria-label={m.id} value={m.bytes} max={m.size} />
                      </>
                    )}
                    <ErrorText>{m.error}</ErrorText>
                  </div>
                );
              })}
            </div>
          </section>
        );
      })}
      {confirming && (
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
                disabled={busy || !!active || packaging || !models.some((m) => m.id === confirming.id && m.state === 'installed')}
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
              {confirming.id.endsWith('-assistant')
                ? 'Wingman will turn off speculative decoding for models using this assistant.'
                : 'Wingman will also remove any custom settings for this model.'}
              {models.some((m) => m.id === confirming.id + '-assistant' && m.state === 'installed') && ' Its assistant will stay installed.'}
            </p>
            {removeError && <div role="alert"><ErrorText>{removeError}</ErrorText></div>}
          </div>
        </Dialog>
      )}
    </div>
  );
}
