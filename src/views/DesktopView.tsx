import { useEffect, useState, type KeyboardEvent } from 'react';
import { Keyboard, Scan, SquarePen } from 'lucide-react';
import { api, type Shortcut } from '../api';
import { ErrorText, Group, Spinner, Toggle } from '../components/ui';
import { keyLabels, platform, recordShortcut } from '../quickEntry';

export function DesktopView() {
  const [prefs, setPrefs] = useState<Shortcut>();
  const [recording, setRecording] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string>();

  useEffect(() => {
    api.shortcut().then(setPrefs).catch((e) => setError(e.message));
  }, []);

  const save = async (next: Shortcut) => {
    setRecording(false);
    setSaving(true);
    setError(undefined);
    try {
      setPrefs(await api.saveShortcut(next));
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setSaving(false);
    }
  };

  const record = (e: KeyboardEvent<HTMLButtonElement>) => {
    if (!prefs || !recording || e.key === 'Tab') return;
    e.preventDefault();
    if (e.repeat || ['Control', 'Alt', 'Meta', 'Shift'].includes(e.key)) return;
    if (e.key === 'Escape') {
      setRecording(false);
      setError(undefined);
      return;
    }
    const shortcut = recordShortcut(e);
    if (!shortcut) {
      setError(`Hold ${platform === 'macos' ? 'Control, Option or Command' : 'Ctrl, Alt or Win'} with a letter, number, function key or Space.`);
      return;
    }
    save({ ...prefs, shortcut });
  };

  return (
    <>
      <header className="app-toolbar window-controls-end">
        <h1 className="app-toolbar-title">Desktop</h1>
      </header>
      <div className="flex-1 overflow-y-auto px-5 pb-6">
        <div className="flex max-w-2xl flex-col gap-5">
          <Group title="Quick Entry" action={
            <button type="button" className="btn btn-secondary" onClick={() => api.showQuickEntry().catch((e) => setError(e.message))}>
              <SquarePen /> Try Quick Entry
            </button>
          }>
            {prefs ? (
              <div className="card divide-y divide-border-subtle">
                <div className="flex items-center gap-4 px-4 py-3">
                  <div className="flex flex-1 flex-col gap-1">
                    <span className="font-medium">Global shortcut</span>
                    <span className="hint">Open a prompt from any app while Wingman is running.</span>
                  </div>
                  <Toggle label="Global shortcut" checked={prefs.enabled} disabled={saving}
                    onChange={(enabled) => save({ ...prefs, enabled })} />
                </div>
                <div className="flex flex-wrap items-center gap-2 px-4 py-3">
                  <Keyboard className="size-4 text-fg-muted" />
                  <span className="mr-auto">Keyboard shortcut</span>
                  <button type="button" onKeyDown={record} onBlur={() => setRecording(false)}
                    aria-label={recording ? 'Press a shortcut' : 'Change keyboard shortcut'}
                    title={recording ? 'Press Escape to cancel' : 'Click to record a new shortcut'}
                    onClick={(event) => {
                      // A mouse click alone does not focus a button in WebKit.
                      event.currentTarget.focus();
                      setRecording(!recording);
                      setError(undefined);
                    }}
                    className="btn btn-secondary h-8 gap-1 px-1.5" disabled={saving}>
                    {recording ? <span className="px-1 text-xs">Press shortcut…</span> :
                      keyLabels(prefs.shortcut).map((key) => (
                        <kbd className="min-w-5 rounded border border-border-subtle bg-bg-surface px-1 font-sans text-xs leading-5" key={key}>{key}</kbd>
                      ))}
                  </button>
                </div>
              </div>
            ) : !error && <Spinner />}
            <ErrorText>{error || prefs?.error}</ErrorText>
            <span className="hint">
              {recording ? 'Press the new combination, or Esc to cancel.' : 'Click the shortcut to change it. You can also open Quick Entry from the Wingman menu.'}
            </span>
          </Group>
          <Group title="Using Quick Entry">
            <div className="flex items-start gap-2.5 text-xs text-fg-muted">
              <Scan className="size-4 shrink-0" />
              <p>Choose <strong className="font-medium">Select area</strong> and drag over the screen to attach a screenshot. You can review or remove it before sending.</p>
            </div>
            <div className="flex items-start gap-2.5 text-xs text-fg-muted">
              <Keyboard className="size-4 shrink-0" />
              <p>Enter sends to a new Chat. Shift + Enter adds a line. Esc dismisses the prompt.</p>
            </div>
          </Group>
        </div>
      </div>
    </>
  );
}
