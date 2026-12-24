import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { ChevronRight, Plus, RefreshCw } from 'lucide-react';
import {
  api,
  providerLabel,
  providerNames,
  type Discovered,
  type DiscoveredList,
  type GatewayModel,
  type Info,
  type LocalOptions,
  type ModelState,
  type Provider,
  type RemoteType,
  type Settings,
} from '../api';
import { LocalModelDialog } from '../components/LocalModelDialog';
import { DownloadList, useDownloads } from '../components/Downloads';
import { PackageProgress, usePackages } from '../components/Packages';
import { storedLayout } from '../packaging';
import { computer } from '../recommend';
import { RemoteProviderDialog } from '../components/RemoteProviderDialog';
import { Dialog, ErrorText, Group, IconButton, MemoryEstimate, Menu, Spinner } from '../components/ui';
import { architectureName, effectiveContext, estimateMemory, formatContext, formatIdle, shortPath } from '../format';
import type { Live } from '../live';

type Editing =
  | { kind: 'downloads' }
  | { kind: 'remote'; type: RemoteType; id?: string }
  | { kind: 'local'; provider?: Provider; initial: LocalOptions; folderName?: string };

/** Local models and cloud providers. */
export function ModelsView({ info, live }: { info?: Info; live: Live }) {
  const [settings, setSettings] = useState<Settings>();
  const [discovered, setDiscovered] = useState<DiscoveredList>();
  const [error, setError] = useState<string>();
  const [editing, setEditing] = useState<Editing>();
  const [rescanning, setRescanning] = useState(false);
  const downloads = useDownloads(editing?.kind === 'downloads');
  const jobs = usePackages();
  const list = useRef<HTMLDivElement>(null);
  const folder = shortPath(discovered?.dir ?? info?.models_dir ?? '', info);

  // The source row may be far below the progress and cancellation controls.
  useEffect(() => {
    if (jobs.job?.id) list.current?.scrollTo({ top: 0 });
  }, [jobs.job?.id]);

  // Status changes when a provider refreshes or a new local folder appears.
  useEffect(() => {
    let cancelled = false;
    api.settings()
      .then((s) => { if (!cancelled) setSettings(s); })
      .catch((e) => { if (!cancelled) setError(e.message); });
    api.discovered()
      .then((d) => { if (!cancelled) setDiscovered(d); })
      .catch(() => {});
    return () => { cancelled = true; };
  }, [live.status]);

  const save = async (next: Settings) => {
    try {
      setSettings(await api.saveSettings(next));
      setError(undefined);
      api.discovered().then(setDiscovered).catch(() => {});
    } catch (e) {
      // A rejected save keeps the stored settings; reload them.
      api.settings().then(setSettings).catch(() => {});
      throw e;
    }
  };

  const upsert = (p: Provider) => {
    if (!settings) return Promise.resolve();
    const exists = p.id && settings.providers.some((x) => x.id === p.id);
    const providers = exists ? settings.providers.map((x) => (x.id === p.id ? p : x)) : [...settings.providers, p];
    return save({ ...settings, providers });
  };

  const remove = (id: string) => {
    if (!settings) return Promise.resolve();
    return save({ ...settings, providers: settings.providers.filter((p) => p.id !== id) });
  };

  const rescan = async () => {
    setRescanning(true);
    try {
      setDiscovered(await api.rescan());
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setRescanning(false);
    }
  };

  const cloud = settings?.providers.filter((p) => p.type !== 'local') ?? [];
  const close = () => setEditing(undefined);
  const closing = (action: () => Promise<void>) => async () => {
    await action();
    close();
  };

  return (
    <>
      <header className="app-toolbar window-controls-end">
        <h1 className="app-toolbar-title">Models</h1>
      </header>

      <div className="flex-1 overflow-y-auto px-5 pb-6" ref={list}>
        {!settings ? (
          error ? <ErrorText>{error}</ErrorText> : <Spinner />
        ) : (
          <div className="flex max-w-2xl flex-col gap-4">
            <ErrorText>{error}</ErrorText>

            <PackageProgress jobs={jobs} />
            <LocalModels
              info={info}
              settings={settings}
              discovered={discovered}
              folder={folder}
              live={live}
              progress={downloads.progress}
              rescanning={rescanning}
              onRescan={rescan}
              onOpen={setEditing}
            />

            <Group
              title="Cloud providers"
              action={
                <Menu
                  trigger={(open) => (
                    <IconButton className="btn-ghost size-6" label="Add cloud provider" aria-haspopup="menu" onClick={open}>
                      <Plus />
                    </IconButton>
                  )}
                  items={(['openai', 'anthropic', 'gemini'] as const).map((type) => ({
                    label: providerNames[type],
                    onSelect: () => setEditing({ kind: 'remote' as const, type }),
                  }))}
                />
              }
            >
              <div className="card row-list overflow-hidden">
                {cloud.length === 0 ? (
                  <Empty>Use the models of an OpenAI, Anthropic or Gemini account with its API key.</Empty>
                ) : (
                  cloud.map((p) => (
                    <Row
                      key={p.id}
                      title={providerLabel(p)}
                      subtitle={providerSummary(p, live.status?.models)}
                      dimmed={p.disabled}
                      onOpen={() => setEditing({ kind: 'remote', type: p.type as RemoteType, id: p.id })}
                    />
                  ))
                )}
              </div>
            </Group>
          </div>
        )}
      </div>

      {editing?.kind === 'remote' && (
        <RemoteProviderDialog
          type={editing.type}
          provider={settings?.providers.find((p) => p.id === editing.id)}
          onClose={close}
          onSave={async (p) => {
            await upsert(p);
            close();
          }}
          onRemove={editing.id ? closing(() => remove(editing.id!)) : undefined}
        />
      )}

      {editing?.kind === 'downloads' && (
        <Dialog title="Download models" width="max-w-lg" onClose={close}>
          <DownloadList downloads={downloads} folder={folder} info={info} free={discovered?.free_bytes} packaging={jobs.active || jobs.busy} />
        </Dialog>
      )}

      {editing?.kind === 'local' && (
        <LocalModelDialog
          info={info}
          initial={editing.initial}
          provider={editing.provider}
          folderName={editing.folderName}
          packageBusy={jobs.active || jobs.busy || !!downloads.active || downloads.busy}
          onPackage={async (action) => {
            await jobs.start(action);
            close();
          }}
          onClose={close}
          onSave={async (p) => {
            await upsert(p);
            close();
          }}
          onReset={
            editing.provider
              ? { remove: !editing.folderName, run: closing(() => remove(editing.provider!.id)) }
              : undefined
          }
        />
      )}
    </>
  );
}

function Row({
  badge,
  detail,
  title,
  subtitle,
  dimmed,
  onOpen,
}: {
  /** A status mark after the title. */
  badge?: ReactNode;
  detail?: ReactNode;
  title: ReactNode;
  subtitle?: ReactNode;
  dimmed?: boolean;
  onOpen?: () => void;
}) {
  const body = (
    <>
      <span className={`flex min-w-0 flex-1 flex-col ${dimmed ? 'opacity-55' : ''}`}>
        <span className="flex min-w-0 items-center gap-1.5">
          <span className="truncate font-medium">{title}</span>
          {badge}
        </span>
        {subtitle && <span className="truncate text-xs text-fg-dim">{subtitle}</span>}
      </span>
      {detail}
      {onOpen && <ChevronRight className="size-3.5 shrink-0 text-fg-dim" />}
    </>
  );

  const row = 'flex min-h-11 w-full items-center gap-3 px-3.5 py-1.5 text-left';
  if (!onOpen) return <div className={row}>{body}</div>;
  return (
    <button
      type="button"
      className={`${row} hover:bg-bg-hover/60 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus`}
      onClick={onOpen}
    >
      {body}
    </button>
  );
}

function Empty({ children }: { children: ReactNode }) {
  return <div className="px-4 py-5 text-center text-xs text-fg-dim">{children}</div>;
}

function providerSummary(provider: Provider, served?: GatewayModel[] | null) {
  if (provider.disabled) return 'Disabled in settings file';
  const ids = provider.models ?? [];
  const types = new Set(served?.filter((m) => m.kind === 'remote' && ids.includes(m.id)).map((m) => m.type));
  const capabilities = [
    types.has('completer') && 'Chat',
    types.has('realtime') && 'Realtime',
    types.has('renderer') && 'Images',
    types.has('synthesizer') && 'Text to speech',
    types.has('transcriber') && 'Speech to text',
    types.has('embedder') && 'Embeddings',
  ].filter(Boolean);
  return (
    <>
      <span>{ids.length} {ids.length === 1 ? 'model' : 'models'}</span>
      {capabilities.length > 0 && ` · ${capabilities.join(', ')}`}
    </>
  );
}

function summary(l: LocalOptions, found?: Discovered, info?: Info, served?: GatewayModel) {
  const parts = [architectureName(found?.architecture ?? l.architecture)];
  if (found?.image_generation || served?.type === 'renderer') {
    return [...parts, 'Image generation', l.bits ? `${l.bits}-bit` : 'Original weights'].join(' · ');
  }
  if (found?.vision || served?.vision) parts.push('Vision');
  if (found?.package || found?.modelopt_nvfp4) parts.push(storedLayout(found));
  else if (found?.experts4 && l.expert_bits && l.expert_bits !== l.bits) {
    parts.push(`${l.bits ? `INT${l.bits}` : 'Original'} · INT${l.expert_bits} experts`);
  }
  if (found?.speech_generation || served?.type === 'synthesizer') parts.push('Text to speech');
  if (found?.transcription || served?.type === 'transcriber') parts.push('Speech to text');
  if (found?.contexts?.length) {
    const context = effectiveContext(found, l, info?.memory.budget);
    parts.push(`${formatContext(context)} context`);
  }
  parts.push(l.idle_timeout ? `${formatIdle(l.idle_timeout)} idle` : 'no idle timeout');
  return parts.join(' · ');
}

const stateNames: Record<ModelState, string> = {
  unloaded: 'Not loaded',
  loading: 'Loading',
  ready: 'Loaded',
  unloading: 'Unloading',
  error: 'Failed to load',
};

interface LocalRow {
  key: string;
  provider?: Provider;
  found?: Discovered;
}

function LocalModels({
  info,
  settings,
  discovered,
  folder,
  live,
  progress,
  rescanning,
  onRescan,
  onOpen,
}: {
  info?: Info;
  settings: Settings;
  discovered?: DiscoveredList;
  folder: string;
  live: Live;
  progress?: string;
  rescanning: boolean;
  onRescan: () => void;
  onOpen: (editing: Editing) => void;
}) {
  const rows = useMemo(() => {
    const result: LocalRow[] = [];
    const configured = new Map(settings.providers.filter((p) => p.type === 'local').map((p) => [p.id, p]));

    for (const found of discovered?.models ?? []) {
      const provider = found.provider ? configured.get(found.provider) : undefined;
      result.push({ key: found.path, found, provider });
    }

    for (const id of discovered?.external ?? []) {
      const provider = configured.get(id);
      if (provider) result.push({ key: id, provider });
    }
    return result;
  }, [settings, discovered]);

  return (
    <Group
      title="Local models"
      action={
        <>
          <IconButton
            className="btn-ghost size-6"
            onClick={onRescan}
            disabled={rescanning}
            label="Look for new models"
          >
            {rescanning ? <Spinner /> : <RefreshCw />}
          </IconButton>
          {progress && <span className="tabular text-xs text-fg-muted" title="Downloading">{progress}</span>}
          <IconButton
            className="btn-ghost size-6"
            label="Download models"
            aria-haspopup="dialog"
            onClick={() => onOpen({ kind: 'downloads' })}
          >
            <Plus />
          </IconButton>
        </>
      }
    >
      <div className="card row-list overflow-hidden">
        {rows.length === 0 && <Empty>Use + to download a model.</Empty>}

        {rows.map(({ key, found, provider }) => {
          if (found && !provider && (!found.supported || found.error)) {
            return (
              <Row
                key={key}
                title={found.name}
                subtitle={<span title={found.error || found.reason}>Not supported</span>}
                dimmed
              />
            );
          }

          const options = provider?.local ?? found?.defaults;
          if (!options) return null;

          const { model, path } = options;
          const taken = !!found && !provider && !found.served;
          const served = live.status?.models?.find((m) => m.id === model);
          const status = live.models.find((m) => m.model === model && m.path === path);
          const state = status?.state;
          const badge = state && state !== 'unloaded' && !provider?.disabled && (
            <span className="dot" data-state={state} title={stateNames[state]} aria-label={stateNames[state]} />
          );
          // A folder outside the manager may still have a memory estimate.
          const budget = info?.memory.budget;
          const pc = computer(info, options.backend || info?.backend || 'cpu');
          const bytes = status?.memory_bytes ?? (found?.supported
            ? estimateMemory(found, options, effectiveContext(found, options, budget))
            : undefined);
          const subtitle = provider?.disabled
            ? 'Disabled in settings file'
            : taken ? 'Another model already uses this name. Open it to rename.' : summary(options, found, info, served);

          return (
            <Row
              key={key}
              title={model}
              badge={<>{badge}{found?.package &&
                <span className="shrink-0 rounded bg-bg-elevated px-1.5 py-0.5 text-[11px] font-medium text-fg-muted">Package</span>}
              </>}
              detail={<MemoryEstimate bytes={bytes} budget={pc.limit || budget} target={pc.target} />}
              subtitle={subtitle}
              dimmed={provider?.disabled || taken}
              onOpen={() => onOpen({ kind: 'local', provider, initial: options, folderName: found?.name })}
            />
          );
        })}
      </div>

      {folder && (
        <p className="hint">
          Wingman scans <span className="selectable font-mono break-all">{folder}</span> automatically.
        </p>
      )}
    </Group>
  );
}
