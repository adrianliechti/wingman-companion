import { useEffect, useMemo, useState } from 'react';
import { Plus, Search } from 'lucide-react';
import { api, providerNames, type CatalogModel, type Provider, type RemoteType } from '../api';
import { Advanced, Dialog, ErrorText, Field, Spinner } from './ui';

const keyHints: Record<RemoteType, string> = {
  openai: 'Create one at platform.openai.com.',
  anthropic: 'Create one at console.anthropic.com.',
  gemini: 'Create one at aistudio.google.com.',
};

const typeLabels: Record<string, string> = {
  embedder: 'Embeddings',
  renderer: 'Images',
  synthesizer: 'Speech',
  transcriber: 'Transcription',
  realtime: 'Realtime',
  reranker: 'Rerank',
  decider: 'Decision',
};

/** Connects a cloud provider: an API key and the models to offer. */
export function RemoteProviderDialog({
  type,
  provider,
  onSave,
  onRemove,
  onClose,
}: {
  type: RemoteType;
  provider?: Provider;
  onSave: (p: Provider) => Promise<void>;
  onRemove?: () => Promise<void>;
  onClose: () => void;
}) {
  const [name, setName] = useState(provider?.name ?? '');
  const [token, setToken] = useState('');
  const [selected, setSelected] = useState<string[]>(provider?.models ?? []);
  const [catalog, setCatalog] = useState<CatalogModel[]>();
  const [fetching, setFetching] = useState(false);
  const [filter, setFilter] = useState('');
  const [showAll, setShowAll] = useState(false);
  const [manual, setManual] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string>();

  const hasKey = token.trim() !== '' || !!provider?.token_hint;

  const fetchModels = async () => {
    if (!hasKey) return;
    setFetching(true);
    setError(undefined);
    try {
      const { models } = await api.catalog(type, token.trim(), provider?.id);
      setCatalog(models);
      if (!provider && selected.length === 0) {
        setSelected(models.filter((m) => m.latest).map((m) => m.id));
      }
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setFetching(false);
    }
  };

  // An existing provider lists models with its stored key.
  useEffect(() => {
    if (provider) fetchModels();
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  // The catalog lists the latest models first. Without any (an unknown
  // lineup), every chat model is offered instead.
  const focused = !!catalog?.some((m) => m.latest);
  const offered = (m: CatalogModel) => selected.includes(m.id) || (focused ? !!m.latest : m.type === 'completer');

  const list = useMemo(() => {
    const byId = new Map<string, CatalogModel>();
    for (const m of catalog ?? []) byId.set(m.id, m);
    for (const id of selected) if (!byId.has(id)) byId.set(id, { id, type: 'completer' });
    const q = filter.trim().toLowerCase();
    return [...byId.values()].filter((m) =>
      q ? m.id.toLowerCase().includes(q) || !!m.name?.toLowerCase().includes(q) : showAll || offered(m),
    );
  }, [catalog, selected, filter, showAll]); // eslint-disable-line react-hooks/exhaustive-deps

  const hidden = catalog?.filter((m) => !offered(m)).length ?? 0;

  const toggle = (id: string) => setSelected((s) => (s.includes(id) ? s.filter((x) => x !== id) : [...s, id]));

  const addManual = () => {
    const id = manual.trim();
    if (id && !selected.includes(id)) setSelected((s) => [...s, id]);
    setManual('');
  };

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
        ...(provider ?? { id: '', type }),
        type,
        name: name.trim() || undefined,
        token: token.trim(),
        models: selected,
      }),
    );

  return (
    <Dialog
      title={provider ? provider.name || providerNames[type] : `Connect ${providerNames[type]}`}
      onClose={onClose}
      width="max-w-lg"
      footer={
        <>
          {onRemove && (
            <button type="button" className="btn btn-danger mr-auto" disabled={saving} onClick={() => run(onRemove)}>
              Remove
            </button>
          )}
          <button type="button" className="btn btn-secondary" onClick={onClose}>
            Cancel
          </button>
          {catalog || provider ? (
            <button type="button" className="btn btn-primary" disabled={!hasKey || selected.length === 0 || saving} onClick={submit}>
              {saving && <Spinner />}
              {provider ? 'Save' : 'Connect'}
            </button>
          ) : (
            <button type="button" className="btn btn-primary" disabled={!hasKey || fetching} onClick={fetchModels}>
              {fetching && <Spinner />}
              Continue
            </button>
          )}
        </>
      }
    >
      <div className="flex flex-col gap-4">
        <Field label="API key" hint={provider?.token_hint ? 'Leave empty to keep the current key.' : keyHints[type]}>
          <input
            className="input"
            type="password"
            value={token}
            autoFocus={!provider}
            placeholder={provider?.token_hint ?? 'Paste your key'}
            onChange={(e) => setToken(e.target.value)}
            onBlur={() => token.trim() && !catalog && fetchModels()}
            onKeyDown={(e) => {
              if (e.key === 'Enter') fetchModels();
            }}
          />
        </Field>

        <ErrorText>{error}</ErrorText>

        {(catalog || selected.length > 0) && (
          <div className="flex flex-col gap-2">
            <div className="flex items-center gap-2">
              <span className="label flex-1">{focused && !showAll && !filter ? 'Latest models' : 'Models'}</span>
              <span className="text-xs text-fg-dim">{selected.length} selected</span>
            </div>

            <div className="card overflow-hidden">
              <div className="flex items-center gap-2 border-b border-border-subtle px-3 py-1.5">
                <Search className="size-3.5 text-fg-dim" />
                <input
                  className="h-6 flex-1 bg-transparent text-[13px] outline-none placeholder:text-fg-dim"
                  placeholder="Search all models"
                  value={filter}
                  onChange={(e) => setFilter(e.target.value)}
                />
                {fetching && <Spinner className="size-3.5 text-fg-dim" />}
              </div>
              <div className="max-h-60 overflow-y-auto py-1">
                {list.map((m) => (
                  <label key={m.id} className="flex cursor-default items-center gap-2.5 px-3 py-1 hover:bg-bg-hover">
                    <input type="checkbox" checked={selected.includes(m.id)} onChange={() => toggle(m.id)} />
                    <span className="min-w-0 flex-1 truncate" title={m.name}>
                      {m.id}
                    </span>
                    {provider && m.latest && !selected.includes(m.id) && (
                      <span className="badge bg-info/10 text-info">New</span>
                    )}
                    {m.type !== 'completer' && <span className="text-[11px] text-fg-dim">{typeLabels[m.type ?? ''] ?? 'Other'}</span>}
                  </label>
                ))}
              </div>
            </div>

            {hidden > 0 && !filter && (
              <button type="button" className="w-fit text-xs text-fg-muted hover:text-fg" onClick={() => setShowAll((v) => !v)}>
                {showAll ? 'Show only the latest models' : `Show all models (${hidden} more)`}
              </button>
            )}
          </div>
        )}

        <Advanced>
          <Field label="Name" hint="Shown in Settings and Activity, to tell several accounts apart.">
            <input className="input" value={name} placeholder={providerNames[type]} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field label="Add a model by ID" hint="For models the provider doesn't list.">
            <div className="flex gap-1.5">
              <input
                className="input"
                value={manual}
                placeholder="model-id"
                onChange={(e) => setManual(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') addManual();
                }}
              />
              <button type="button" className="btn btn-secondary" disabled={!manual.trim()} onClick={addManual}>
                <Plus />
                Add
              </button>
            </div>
          </Field>
        </Advanced>
      </div>
    </Dialog>
  );
}
