import { useEffect, useMemo, useState, type ReactNode } from 'react';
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
import { RemoteProviderDialog } from '../components/RemoteProviderDialog';
import { ErrorText, Group, IconButton, Intro, MemoryEstimate, Menu, Spinner, Toggle } from '../components/ui';
import { architectureName, effectiveContext, estimateMemory, formatContext, formatIdle, shortPath } from '../format';
import type { Live } from '../live';

type Editing =
  | { kind: 'remote'; type: RemoteType; id?: string }
  | { kind: 'local'; provider?: Provider; defaults?: LocalOptions; external?: boolean };

/** Local models and cloud providers. */
export function ModelsView({ info, live }: { info?: Info; live: Live }) {
  const [settings, setSettings] = useState<Settings>();
  const [discovered, setDiscovered] = useState<DiscoveredList>();
  const [error, setError] = useState<string>();
  const [editing, setEditing] = useState<Editing>();
  const [rescanning, setRescanning] = useState(false);
  const adding = editing?.kind === 'local' && !editing.provider && !editing.defaults;
  const downloads = useDownloads(adding);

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

  const report = (p: Promise<void>) => p.catch((e) => setError((e as Error).message));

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

  const setEnabled = (p: Provider, enabled: boolean) => report(upsert({ ...p, disabled: !enabled }));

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

      <div className="flex-1 overflow-y-auto px-5 pb-6">
        {!settings ? (
          error ? <ErrorText>{error}</ErrorText> : <Spinner />
        ) : (
          <div className="flex max-w-2xl flex-col gap-4">
            <Intro>Download a model, add a folder or connect a cloud provider.</Intro>
            <ErrorText>{error}</ErrorText>

            <LocalModels
              info={info}
              settings={settings}
              discovered={discovered}
              live={live}
              progress={downloads.progress}
              rescanning={rescanning}
              onRescan={rescan}
              onOpen={setEditing}
              onDisable={(defaults) => report(upsert({ id: '', type: 'local', disabled: true, local: defaults }))}
              onToggle={setEnabled}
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
                {settings.providers.filter((p) => p.type !== 'local').length === 0 ? (
                  <Empty>Use the models of an OpenAI, Anthropic or Gemini account with its API key.</Empty>
                ) : (
                  settings.providers
                    .filter((p) => p.type !== 'local')
                    .map((p) => (
                      <Row
                        key={p.id}
                        title={providerLabel(p)}
                        subtitle={providerSummary(p, live.status?.models)}
                        dimmed={p.disabled}
                        onOpen={() => setEditing({ kind: 'remote', type: p.type as RemoteType, id: p.id })}
                        toggle={<Toggle checked={!p.disabled} label="On" onChange={(on) => setEnabled(p, on)} />}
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

      {editing?.kind === 'local' && (
        <LocalModelDialog
          info={info}
          downloads={adding && (
            <DownloadList downloads={downloads} folder={shortPath(discovered?.dir ?? info?.models_dir ?? '', info)} />
          )}
          provider={editing.provider}
          defaults={editing.defaults}
          onClose={close}
          onSave={async (p) => {
            await upsert(p);
            close();
          }}
          onReset={
            editing.provider
              ? { remove: !!editing.external, run: closing(() => remove(editing.provider!.id)) }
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
  toggle,
}: {
  /** A status mark after the title. */
  badge?: ReactNode;
  detail?: ReactNode;
  title: ReactNode;
  subtitle?: ReactNode;
  dimmed?: boolean;
  onOpen?: () => void;
  toggle?: ReactNode;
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

  return (
    <div className={`flex items-center gap-3 pr-3.5 ${onOpen ? 'hover:bg-bg-hover/60' : ''}`}>
      {onOpen ? (
        <button type="button" className="flex min-h-11 min-w-0 flex-1 items-center gap-3 py-1.5 pl-3.5 text-left" onClick={onOpen}>
          {body}
        </button>
      ) : (
        <div className="flex min-h-11 min-w-0 flex-1 items-center gap-3 py-1.5 pl-3.5">{body}</div>
      )}
      {toggle}
    </div>
  );
}

function Empty({ children }: { children: ReactNode }) {
  return <div className="px-4 py-5 text-center text-xs text-fg-dim">{children}</div>;
}

function providerSummary(provider: Provider, served?: GatewayModel[] | null) {
  if (provider.disabled) return 'Off';
  const ids = provider.models ?? [];
  const types = new Set(served?.filter((m) => m.kind === 'remote' && ids.includes(m.id)).map((m) => m.type));
  const capabilities = [
    types.has('completer') && 'Chat',
    types.has('realtime') && 'Realtime',
    types.has('renderer') && 'Images',
    (types.has('transcriber') || types.has('synthesizer')) && 'Speech',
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
  model: string;
  provider?: Provider;
  found?: Discovered;
  kind: 'auto' | 'custom' | 'external' | 'unsupported' | 'taken';
}

function LocalModels({
  info,
  settings,
  discovered,
  live,
  progress,
  rescanning,
  onRescan,
  onOpen,
  onDisable,
  onToggle,
}: {
  info?: Info;
  settings: Settings;
  discovered?: DiscoveredList;
  live: Live;
  progress?: string;
  rescanning: boolean;
  onRescan: () => void;
  onOpen: (editing: Editing) => void;
  onDisable: (defaults: LocalOptions) => void;
  onToggle: (p: Provider, enabled: boolean) => void;
}) {
  const rows = useMemo(() => {
    const result: LocalRow[] = [];
    const matched = new Set<string>();

    for (const d of discovered?.models ?? []) {
      const provider = settings.providers.find((p) => p.id === d.provider);
      if (provider) {
        matched.add(provider.id);
        result.push({ key: d.path, model: provider.local?.model ?? d.suggested_model, provider, found: d, kind: 'custom' });
      } else if (!d.supported || d.error) {
        result.push({ key: d.path, model: d.name, found: d, kind: 'unsupported' });
      } else {
        result.push({ key: d.path, model: d.defaults.model, found: d, kind: d.served ? 'auto' : 'taken' });
      }
    }

    for (const p of settings.providers) {
      if (p.type === 'local' && !matched.has(p.id)) {
        result.push({ key: p.id, model: p.local?.model ?? '', provider: p, kind: 'external' });
      }
    }

    return result;
  }, [settings, discovered]);

  const folder = shortPath(discovered?.dir ?? info?.models_dir ?? '', info);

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
            label="Add local model"
            title="Download a model or add a folder"
            aria-haspopup="dialog"
            onClick={() => onOpen({ kind: 'local' })}
          >
            <Plus />
          </IconButton>
        </>
      }
    >

      <div className="card row-list overflow-hidden">
        {rows.length === 0 && (
          <Empty>
            Use + to download a model or add an existing folder.
          </Empty>
        )}

        {rows.map((row) => {
          const p = row.provider;
          const found = row.found;
          const served = live.status?.models?.find((m) => m.id === row.model);
          const options = p?.local ?? found?.defaults;
          const status = live.models.find((m) => m.model === row.model && m.path === options?.path);
          const state = status?.state;
          const badge = state && state !== 'unloaded' && !p?.disabled && (
            <span className="dot" data-state={state} title={stateNames[state]} aria-label={stateNames[state]} />
          );
          // The manager reports the same estimate it reserves. Disabled
          // folders are outside the manager but still have an inspection.
          const budget = info?.memory.budget;
          const bytes = status?.memory_bytes ?? (found?.supported && options
            ? estimateMemory(found, options, effectiveContext(found, options, budget))
            : undefined);
          const memory = <MemoryEstimate bytes={bytes} budget={budget} />;

          switch (row.kind) {
            case 'unsupported':
              return (
                <Row
                  key={row.key}
                  title={row.model}
                  subtitle={<span title={found!.error || found!.reason}>Not supported</span>}
                  dimmed
                />
              );

            case 'taken':
              return (
                <Row
                  key={row.key}
                  title={row.model}
                  subtitle="Another model already uses this name. Open it to rename."
                  detail={memory}
                  dimmed
                  onOpen={() => onOpen({ kind: 'local', defaults: found!.defaults })}
                />
              );

            case 'auto':
              return (
                <Row
                  key={row.key}
                  badge={badge}
                  detail={memory}
                  title={row.model}
                  subtitle={summary(found!.defaults, found, info)}
                  onOpen={() => onOpen({ kind: 'local', defaults: found!.defaults })}
                  toggle={<Toggle checked label="On" onChange={() => onDisable(found!.defaults)} />}
                />
              );

            default:
              return (
                <Row
                  key={row.key}
                  badge={badge}
                  detail={memory}
                  title={row.model}
                  subtitle={p!.disabled ? 'Off' : p!.local ? summary(p!.local, found, info, served) : ''}
                  dimmed={p!.disabled}
                  onOpen={() =>
                    onOpen({ kind: 'local', provider: p, external: row.kind === 'external' })
                  }
                  toggle={<Toggle checked={!p!.disabled} label="On" onChange={(on) => onToggle(p!, on)} />}
                />
              );
          }
        })}
      </div>

      {rows.length > 0 && (
        <p className="hint">
          Models in <span className="selectable font-mono break-all">{folder}</span> are added automatically.
        </p>
      )}
    </Group>
  );
}
