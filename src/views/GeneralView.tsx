import { useEffect, useState } from 'react';
import { api, type Info, type Settings } from '../api';
import { ErrorText, Field, Group, Intro, Segmented, Spinner, type Option } from '../components/ui';
import { formatBytes } from '../format';

/** The default share of memory local models may use, in percent. */
const defaultMemory = 75;

/** Server access and how local models use this computer. */
export function GeneralView({ info, onSaved }: { info?: Info; onSaved: () => void }) {
  const [settings, setSettings] = useState<Settings>();
  const [error, setError] = useState<string>();

  useEffect(() => {
    api
      .settings()
      .then(setSettings)
      .catch((e) => setError(e.message));
  }, []);

  const save = async (next: Settings) => {
    try {
      setSettings(await api.saveSettings(next));
      onSaved();
    } catch (e) {
      // A rejected save keeps the stored settings; reload them.
      api.settings().then(setSettings).catch(() => {});
      throw e;
    }
  };

  return (
    <>
      <header className="app-toolbar window-controls-end">
        <h1 className="app-toolbar-title">General</h1>
      </header>

      <div className="flex-1 overflow-y-auto px-5 pb-6">
        <div className="flex max-w-lg flex-col gap-5">
          <Intro>Who can reach the API, and how much of this computer local models use.</Intro>
          {!settings ? (
            error ? <ErrorText>{error}</ErrorText> : <Spinner />
          ) : (
            <General settings={settings} info={info} onSave={save} />
          )}
        </div>
      </div>
    </>
  );
}

function randomToken() {
  const bytes = crypto.getRandomValues(new Uint8Array(24));
  return 'wm-' + Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
}

type Access = 'local' | 'network';

function splitAddress(address: string): { host: string; port: string } {
  const i = address.lastIndexOf(':');
  return i < 0 ? { host: address, port: '' } : { host: address.slice(0, i), port: address.slice(i + 1) };
}

function accessOf(host: string): Access {
  return ['127.0.0.1', 'localhost', '[::1]', '::1'].includes(host) ? 'local' : 'network';
}

const loadedChoices: Option<number>[] = [
  { value: 1, label: '1' },
  { value: 2, label: '2' },
  { value: 3, label: '3' },
  { value: 0, label: 'No limit' },
];

const memoryChoices: Option<number>[] = [50, 60, 75, 90].map((v) => ({ value: v, label: `${v}%` }));

/** Adds a stored value that is not among the choices, in order. */
function withValue(choices: Option<number>[], value: number, label: string): Option<number>[] {
  if (choices.some((c) => c.value === value)) return choices;
  return [...choices, { value, label }].sort((a, b) => (a.value || Infinity) - (b.value || Infinity));
}

function General({ settings, info, onSave }: { settings: Settings; info?: Info; onSave: (s: Settings) => Promise<void> }) {
  const stored = splitAddress(settings.server.address);
  const storedMemory = settings.engine.max_memory || defaultMemory;
  const [access, setAccess] = useState<Access>(accessOf(stored.host));
  const [port, setPort] = useState(stored.port);
  const [token, setToken] = useState(settings.server.token ?? '');
  const [memory, setMemory] = useState(storedMemory);
  const [maxLoaded, setMaxLoaded] = useState(settings.engine.max_loaded);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string>();
  const [saved, setSaved] = useState(false);

  // Show the stored settings: on load, after a save and on Revert.
  const reset = () => {
    const a = splitAddress(settings.server.address);
    setAccess(accessOf(a.host));
    setPort(a.port);
    setToken(settings.server.token ?? '');
    setMemory(settings.engine.max_memory || defaultMemory);
    setMaxLoaded(settings.engine.max_loaded);
    setError(undefined);
  };
  useEffect(reset, [settings]);

  // Keep a specific host as configured unless access changes.
  const host = access === accessOf(stored.host) ? stored.host : access === 'local' ? '127.0.0.1' : '0.0.0.0';
  const address = `${host}:${port}`;

  const dirty =
    address !== settings.server.address ||
    token !== (settings.server.token ?? '') ||
    memory !== storedMemory ||
    maxLoaded !== settings.engine.max_loaded;

  const loaded = withValue(loadedChoices, maxLoaded, String(maxLoaded));
  const memories = withValue(memoryChoices, memory, `${memory}%`);

  const total = info?.memory.total ?? 0;

  const submit = async () => {
    setSaving(true);
    setError(undefined);
    try {
      await onSave({
        ...settings,
        server: { address, token },
        engine: { max_loaded: maxLoaded, max_memory: memory },
      });
      setSaved(true);
      setTimeout(() => setSaved(false), 1500);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="flex flex-col gap-6">
      <Group title="Server">
        <div className="flex flex-col gap-1">
          <span className="label">Accessible from</span>
          <div className="flex gap-1.5">
            <Segmented
              label="Accessible from"
              value={access}
              options={[
                { value: 'local', label: 'This computer' },
                { value: 'network', label: 'Local network' },
              ]}
              onChange={setAccess}
            />
            <input
              className="input tabular w-20 shrink-0"
              value={port}
              aria-label="Port"
              title="Port"
              inputMode="numeric"
              onChange={(e) => setPort(e.target.value.replace(/[^0-9]/g, ''))}
            />
          </div>
          <span className={`hint ${access === 'network' && !token ? 'text-warning' : ''}`}>
            {access === 'local'
              ? 'Only apps on this computer can connect.'
              : token
                ? 'Other computers connect with the access token.'
                : 'Anyone on your network can use your models and API keys. Set an access token.'}
          </span>
        </div>

        <Field label="Access token" hint="Optional. Apps then send it as their API key.">
          <div className="flex gap-1.5">
            <input
              className="input font-mono text-xs"
              value={token}
              placeholder="None"
              onChange={(e) => setToken(e.target.value)}
              spellCheck={false}
            />
            <button type="button" className="btn btn-secondary" onClick={() => setToken(randomToken())}>
              Generate
            </button>
          </div>
        </Field>
      </Group>

      <Group title="Local models">
        <Field
          label="Maximum memory"
          hint={
            total
              ? `Up to ${formatBytes((total * memory) / 100)} of ${formatBytes(total)}. Automatic context sizes models to fit.`
              : 'Automatic context sizes models to fit.'
          }
          group
        >
          <Segmented label="Maximum memory" value={memory} options={memories} onChange={setMemory} />
        </Field>

        <Field label="Models in memory" hint="Loading one more unloads the least recently used." group>
          <Segmented label="Models in memory" value={maxLoaded} options={loaded} onChange={setMaxLoaded} />
        </Field>
      </Group>

      <ErrorText>{error}</ErrorText>

      {/* Changes wait for Save, so a half-typed port never rebinds the server. */}
      {dirty || saving ? (
        <div className="flex items-center gap-2 border-t border-border-subtle pt-3">
          <span className="hint flex-1">Unsaved changes</span>
          <button type="button" className="btn btn-ghost" disabled={saving} onClick={reset}>
            Revert
          </button>
          <button type="button" className="btn btn-primary" disabled={!port || saving} onClick={submit}>
            {saving && <Spinner />}
            Save
          </button>
        </div>
      ) : (
        saved && <span className="self-end text-xs text-success">Saved</span>
      )}
    </div>
  );
}
