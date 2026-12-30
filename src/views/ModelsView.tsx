import { useEffect, useRef, useState, type ReactNode } from 'react';
import { ChevronRight, Cpu, Folder, Pause, Plus, RefreshCw, X } from 'lucide-react';
import {
  api,
  providerLabel,
  providerNames,
  type DiscoveredList,
  type GatewayModel,
  type Info,
  type LocalOptions,
  type Provider,
  type RemoteType,
  type Settings,
} from '../api';
import { LocalModelDialog } from '../components/LocalModelDialog';
import { percent, RemoveDownloadDialog, useDownloads } from '../components/Downloads';
import { PackageProgress, usePackages } from '../components/Packages';
import { ModelRow } from '../components/ModelLibrary';
import { families, groups, installed, type Section } from '../library';
import { computer } from '../recommend';
import { RemoteProviderDialog } from '../components/RemoteProviderDialog';
import { ErrorText, Group, IconButton, Menu, Segmented, Spinner } from '../components/ui';
import { formatBytes, shortPath } from '../format';
import type { Live } from '../live';

type Editing =
  | { kind: 'remote'; type: RemoteType; id?: string }
  | { kind: 'local'; provider?: Provider; initial: LocalOptions; folderName?: string };

/** Local models and cloud providers. */
export function ModelsView({ info, live }: { info?: Info; live: Live }) {
  const [settings, setSettings] = useState<Settings>();
  const [discovered, setDiscovered] = useState<DiscoveredList>();
  const [error, setError] = useState<string>();
  const [editing, setEditing] = useState<Editing>();
  const [rescanning, setRescanning] = useState(false);
  const [section, setSection] = useState<Section>('Installed');
  const [expanded, setExpanded] = useState<string>();
  const [selected, setSelected] = useState<Record<string, string>>({});
  const jobs = usePackages();
  const downloads = useDownloads(section, discovered, jobs.active || jobs.busy);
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
      .catch((e) => { if (!cancelled) setError(e.message); });
    return () => { cancelled = true; };
  }, [live.status, downloads.latest?.id]);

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
      setError(undefined);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setRescanning(false);
    }
  };

  const pc = computer(info, info?.backend || 'cpu');
  const free = discovered?.free_bytes;
  const items = families(downloads.models, discovered, settings?.providers ?? []);
  const sections = groups(items, section);
  const changeSection = (value: Section) => {
    list.current?.scrollTo({ top: 0 });
    setSection(value);
    setExpanded(undefined);
  };
  const transfer = downloads.active ?? downloads.latest;
  const transferLabel = downloads.active ? `Installing · ${percent(downloads.active)}%`
    : transfer?.state === 'failed' ? 'Download failed' : transfer?.state === 'paused' ? 'Paused' : 'Installed';
  const showTransfer = () => {
    if (!transfer) return;
    const family = items.find((f) => f.versions.some((v) => v.download === transfer || v.helper === transfer));
    const version = family?.versions.find((v) => v.download === transfer || v.helper === transfer);
    if (!family || !version) return;
    setSection(family.versions.some(installed) ? 'Installed' : 'Discover');
    setExpanded(family.key);
    setSelected({ ...selected, [family.key]: version.id });
    if (!downloads.active) downloads.dismiss();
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
        <div className="mr-2 w-40">
          <Segmented label="Model list" value={section} onChange={changeSection} options={[
            { label: 'Installed', value: 'Installed' }, { label: 'Discover', value: 'Discover' },
          ]} />
        </div>
      </header>

      <div className="flex-1 overflow-y-auto px-5 pb-6" ref={list}>
        {!settings ? (
          error ? <ErrorText>{error}</ErrorText> : <Spinner />
        ) : (
          <div className="flex max-w-2xl flex-col gap-4">
            <ErrorText>{error}</ErrorText>

            <PackageProgress jobs={jobs} />
            <ErrorText>{downloads.error}</ErrorText>
            {section === 'Discover' && downloads.models.some((m) => m.offline) && (
              <p className="hint">Offline mode is on. Only files already on this computer can be installed.</p>
            )}
            {downloads.packaging && <p className="hint">Downloads will be available when the package operation finishes.</p>}
            {!sections.length && (!discovered || (!downloads.models.length && !downloads.error) ? <Spinner /> : (
              <div className="card flex flex-col items-center gap-2 px-4 py-5">
                {section === 'Installed' ? (
                  <>
                    <span className="text-fg-muted">No local models yet</span>
                    <button type="button" className="btn btn-primary" onClick={() => changeSection('Discover')}>Discover models</button>
                  </>
                ) : <span className="hint">All available families are in Installed. Open one to see other versions.</span>}
              </div>
            ))}
            {sections.map((group) => (
              <Group key={group.title} title={group.title} action={<span className="hint">{group.hint}</span>}>
                <div className="@container card row-list overflow-hidden bg-bg">
                  {group.items.map((family) => (
                    <ModelRow
                      key={family.key} family={family} info={info} live={live} free={free} downloads={downloads}
                      expanded={expanded === family.key} selected={selected[family.key]}
                      onExpand={() => setExpanded(expanded === family.key ? undefined : family.key)}
                      onSelect={(id) => setSelected({ ...selected, [family.key]: id })}
                      onEdit={({ found, provider, options }) => {
                        if (options) setEditing({ kind: 'local', initial: options, provider, folderName: found?.name });
                      }}
                      onSave={upsert}
                    />
                  ))}
                </div>
              </Group>
            ))}
            {section === 'Installed' ? (
              <>
                {folder && (
                  <div className="hint flex min-w-0 items-center gap-2">
                    <Folder className="size-3.5 shrink-0" />
                    <span className="selectable min-w-0 truncate" title={folder}>{folder}</span>
                    <IconButton className="btn-ghost size-6" onClick={rescan} disabled={rescanning} label="Look for new models">
                      {rescanning ? <Spinner /> : <RefreshCw />}
                    </IconButton>
                  </div>
                )}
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
              </>
            ) : sections.length > 0 && (
              <p className="hint">For other versions of an installed model, open its row in Installed.</p>
            )}
          </div>
        )}
      </div>

      <footer className="hint flex flex-col gap-2 border-t border-border-subtle px-5 py-2.5">
        {transfer && (
          <div className="flex items-center gap-2" role="status">
            <button type="button" onClick={showTransfer} className="min-w-0 flex-1 truncate text-left text-fg hover:underline">
              {transferLabel} · {transfer.id}
            </button>
            {downloads.active ? (
              <IconButton className="btn-ghost size-6" label="Pause download" disabled={downloads.busy} onClick={() => downloads.toggle(transfer)}>
                <Pause />
              </IconButton>
            ) : <IconButton className="btn-ghost size-6" label="Dismiss" onClick={downloads.dismiss}><X /></IconButton>}
          </div>
        )}
        <div className="flex flex-wrap items-center gap-x-2">
          <Cpu className="size-3.5" />
          <span className="mr-auto">{pc.name} · {pc.limit ? `${formatBytes(pc.limit)} ${pc.label}` : pc.issue}</span>
          {free !== undefined && free >= 0 && <span>{formatBytes(free) || '0 B'} free on disk</span>}
        </div>
      </footer>
      {downloads.confirming && <RemoveDownloadDialog folder={folder} downloads={downloads} />}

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
          initial={editing.initial}
          provider={editing.provider}
          folderName={editing.folderName}
          packageBusy={downloads.locked}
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
  title,
  subtitle,
  dimmed,
  onOpen,
}: {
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
        </span>
        {subtitle && <span className="truncate text-xs text-fg-dim">{subtitle}</span>}
      </span>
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
    types.has('reranker') && 'Reranking',
    types.has('decider') && 'Decisions',
  ].filter(Boolean);
  return (
    <>
      <span>{ids.length} {ids.length === 1 ? 'model' : 'models'}</span>
      {capabilities.length > 0 && ` · ${capabilities.join(', ')}`}
    </>
  );
}
