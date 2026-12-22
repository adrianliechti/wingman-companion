import { useEffect, useState } from 'react';
import { Check, Download, Pause, Play, RotateCw } from 'lucide-react';
import { api, type DownloadModel } from '../api';
import { formatBytes } from '../format';
import { ErrorText, IconButton, Spinner } from './ui';

const sections = ['Chat and vision', 'Image generation', 'Muse assistants'];

function section(id: string) {
  if (id.endsWith('-assistant')) return sections[2];
  return id.startsWith('Qwen-Image-') ? sections[1] : sections[0];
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

  const toggle = async (model: DownloadModel) => {
    setError(undefined);
    setBusy(true);
    try {
      setModels(await api.download(model.id, model.state === 'downloading'));
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return { models, active, progress: active && `${percent(active)}%`, busy, error: error ?? loadError, toggle };
}

export function DownloadList({ folder, downloads }: { folder: string; downloads: ReturnType<typeof useDownloads> }) {
  const { models, active, busy, error, toggle } = downloads;

  return (
    <div className="flex flex-col gap-2">
      <p className="hint">
        Downloads from Hugging Face continue in the background.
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
                      <span className="min-w-0 flex-1 truncate font-medium" title={m.repo}>{m.id}</span>
                      <span className="tabular text-xs text-fg-dim">
                        {partial && `${formatBytes(m.bytes)} of `}{formatBytes(m.size)}
                        {running && (percent(m) === 100 ? ' · Verifying…' : ` · ${percent(m)}%`)}
                      </span>
                      {m.state === 'installed' ? (
                        <span role="img" aria-label={`${m.id} installed`} title="Installed" className="grid size-6 place-items-center text-success">
                          <Check className="size-3.5" />
                        </span>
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
    </div>
  );
}
