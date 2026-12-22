import { useEffect, useRef, useState } from 'react';
import { Check, RefreshCw, Trash2 } from 'lucide-react';
import { providerNames, type Provider, type RemoteType } from '../api';
import { Advanced, Dialog, ErrorText, Field, IconButton, Spinner } from './ui';

const keyHints: Record<RemoteType, string> = {
  openai: 'Create one at platform.openai.com.',
  anthropic: 'Create one at console.anthropic.com.',
  gemini: 'Create one at aistudio.google.com.',
};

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
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string>();
  const hasKey = token.trim() !== '' || !!provider?.token_hint;
  const keyInput = useRef<HTMLInputElement>(null);
  const refreshOnly = provider && !token.trim() && name === (provider.name ?? '');

  useEffect(() => {
    if (!provider) keyInput.current?.focus();
  }, [provider]);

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

  const submit = () => {
    if (!hasKey || saving) return;
    run(() =>
      onSave({
        ...(provider ?? { id: '', type }),
        name: name.trim() || undefined,
        token: token.trim(),
        refresh_models: true,
      }),
    );
  };

  return (
    <Dialog
      title={provider ? provider.name || providerNames[type] : `Connect ${providerNames[type]}`}
      onClose={onClose}
      width="max-w-lg"
      footer={
        <>
          {onRemove && (
            <IconButton className="btn-danger mr-auto" label="Remove provider" disabled={saving} onClick={() => run(onRemove)}>
              <Trash2 />
            </IconButton>
          )}
          <IconButton
            className="btn-primary"
            label={provider ? 'Save and refresh' : 'Connect'}
            disabled={!hasKey || saving}
            onClick={submit}
          >
            {saving ? <Spinner /> : refreshOnly ? <RefreshCw /> : <Check />}
          </IconButton>
        </>
      }
    >
      <div className="flex flex-col gap-4">
        <Field label="API key" hint={provider?.token_hint ? 'Leave empty to keep the current key.' : keyHints[type]}>
          <input
            className="input"
            type="password"
            value={token}
            disabled={saving}
            ref={keyInput}
            placeholder={provider?.token_hint ?? 'Paste your key'}
            onChange={(e) => setToken(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') submit();
            }}
          />
        </Field>
        <ErrorText>{error}</ErrorText>
        <div className="flex flex-col gap-2">
          <p className="hint">
            Wingman refreshes models at startup and keeps one stable release per supported family.
            It skips dated snapshots and “latest” aliases.
          </p>
          {provider?.models?.length && !token.trim() ? (
            <div className="flex flex-col gap-1.5">
              <span className="label">Current models · {provider.models.length}</span>
              <ul className="selectable flex max-h-32 flex-wrap gap-1 overflow-y-auto">
                {provider.models.map((id) => (
                  <li key={id} className="rounded bg-bg-surface px-1.5 py-0.5 font-mono text-xs">{id}</li>
                ))}
              </ul>
            </div>
          ) : null}
        </div>
        <Advanced>
          <Field label="Name" hint="Use a name to tell accounts apart in Models and the request log.">
            <input className="input" value={name} disabled={saving} placeholder={providerNames[type]} onChange={(e) => setName(e.target.value)} />
          </Field>
        </Advanced>
      </div>
    </Dialog>
  );
}
