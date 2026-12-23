import { useEffect, useState } from 'react';
import { Download, Folder, Pause, Play, RotateCw, Trash2 } from 'lucide-react';
import { api, type DownloadModel } from '../api';
import { formatBytes } from '../format';
import { Dialog, ErrorText, IconButton, Spinner } from './ui';

const sections = ['Chat and vision', 'Image generation', 'Speech', 'Muse assistants'];
const speech: Record<string, string> = {
  'chatterbox-turbo': 'Text to speech',
  'whisper-large-v3-turbo': 'Speech to text',
};

function section(id: string) {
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

export function DownloadList({ folder, downloads }: { folder: string; downloads: ReturnType<typeof useDownloads> }) {
  const { models, active, busy, error, toggle, remove } = downloads;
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
      <p className="hint">
        Model downloads continue in the background.
        <span className="selectable block truncate font-mono" title={folder}>{folder}</span>
      </p>
      <ErrorText>{error}</ErrorText>
      {!models.length && !error && <Spinner />}
      {sections.map((group) => {
        const items = models.filter((m) => section(m.id) === group);
        if (!items.length) return null;
        return (
          <section key={group} className="flex flex-col gap-1">
            <div className="flex items-baseline justify-between gap-2">
              <h3 className="font-semibold">{group}</h3>
              {items.some((m) => m.state === 'blocked') && <span className="hint">Requires the matching Muse model</span>}
            </div>
            <div className="card row-list overflow-hidden">
              {items.map((m) => {
                const running = m.state === 'downloading';
                const partial = m.bytes > 0 && m.state !== 'installed';
                const blocked = m.state === 'blocked';
                const action = running ? 'Pause' : m.state === 'paused' ? 'Resume' : m.state === 'failed' ? 'Retry' : 'Download';
                const Icon = { Pause, Resume: Play, Retry: RotateCw, Download }[action];
                return (
                  <div className="flex flex-col gap-1 pr-1.5 pl-3 py-0.5" key={m.id}>
                    <div className="flex items-center gap-2">
                      <span className="min-w-0 flex-1 truncate font-medium" title={m.repo}>
                        {m.id}
                        {speech[m.id] && <span className="hint font-normal"> · {speech[m.id]}</span>}
                      </span>
                      <span className="tabular text-xs text-fg-dim">
                        {partial && `${formatBytes(m.bytes)} of `}{formatBytes(m.size)}
                        {running && (percent(m) === 100 ? ' · Verifying…' : ` · ${percent(m)}%`)}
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
                          disabled={busy || !!active}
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
                          disabled={busy || blocked || (!!active && !running)}
                          onClick={() => toggle(m)}
                        >
                          <Icon />
                        </IconButton>
                      )}
                    </div>
                    {(partial || running) && (
                      <progress className="mb-1 h-1 w-full accent-accent" aria-label={m.id} value={m.bytes} max={m.size} />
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
                disabled={busy || !!active || !models.some((m) => m.id === confirming.id && m.state === 'installed')}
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
