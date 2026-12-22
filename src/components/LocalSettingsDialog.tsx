import { useEffect, useState } from 'react';
import { Check } from 'lucide-react';
import { api, type Info, type Settings } from '../api';
import { formatBytes } from '../format';
import { Dialog, ErrorText, Field, IconButton, Segmented, Spinner } from './ui';

const defaultMemory = 75;

export function LocalSettingsDialog({
  info,
  onClose,
  onSaved,
}: {
  info?: Info;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [settings, setSettings] = useState<Settings>();
  const [port, setPort] = useState('');
  const [memory, setMemory] = useState(defaultMemory);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string>();

  useEffect(() => {
    let current = true;
    api.settings().then((s) => {
      if (!current) return;
      setSettings(s);
      setPort(s.server.address.split(':').pop() ?? '');
      setMemory(s.engine.max_memory || defaultMemory);
    }).catch((e) => { if (current) setError(e.message); });
    return () => { current = false; };
  }, []);

  const total = info?.memory.total ?? 0;
  const storedMemory = settings?.engine.max_memory || defaultMemory;
  const choices = [...new Set([50, 60, 75, 90, storedMemory])].sort((a, b) => a - b);
  const address = `127.0.0.1:${port}`;
  // Keep an existing dynamically allocated port when editing just the budget.
  const valid = (/^[1-9]\d{0,4}$/.test(port) && Number(port) <= 65535) || (port === '0' && address === settings?.server.address);
  const dirty = address !== settings?.server.address || memory !== storedMemory;

  const save = async () => {
    if (!settings || !dirty || !valid || saving) return;
    setSaving(true);
    setError(undefined);
    try {
      await api.saveSettings({ ...settings, server: { address }, engine: { max_memory: memory } });
      onSaved();
      onClose();
    } catch (e) {
      setError((e as Error).message);
      setSaving(false);
    }
  };

  return (
    <Dialog
      title="Local settings"
      width="max-w-md"
      onClose={onClose}
      footer={
        <IconButton className="btn-primary" label="Save" disabled={!settings || !dirty || !valid || saving} onClick={save}>
          {saving ? <Spinner /> : <Check />}
        </IconButton>
      }
    >
      <div className="flex flex-col gap-4">
        {settings ? (
          <>
            <Field label="API port" hint={valid ? 'Wingman listens on 127.0.0.1 only.' : 'Use a port between 1 and 65535.'}>
              <input
                className="input tabular"
                aria-label="API port"
                aria-invalid={!valid}
                inputMode="numeric"
                value={port}
                disabled={saving}
                onChange={(e) => setPort(e.target.value.trim())}
                onKeyDown={(e) => { if (e.key === 'Enter') save(); }}
              />
            </Field>
            <Field
              label="Maximum memory"
              hint={total
                ? `Local models and their context caches share ${formatBytes((total * memory) / 100)} of ${formatBytes(total)}.`
                : 'Wingman loads one model at a time when system memory is unknown.'}
              group
            >
              <Segmented
                label="Maximum memory"
                value={memory}
                options={choices.map((value) => ({ value, label: `${value}%` }))}
                onChange={setMemory}
              />
            </Field>
          </>
        ) : !error && <Spinner />}
        <ErrorText>{error}</ErrorText>
      </div>
    </Dialog>
  );
}
