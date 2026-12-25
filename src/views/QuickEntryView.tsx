import { useEffect, useMemo, useRef, useState } from 'react';
import { ArrowUp, Scan, X } from 'lucide-react';
import { api, type GatewayModel, type View } from '../api';
import { checkImage } from '../chatAttachments';
import { IconButton, Select, Spinner } from '../components/ui';
import { useLive, useViewCommand } from '../live';
import { modelOptions, rememberModel } from '../models';
import { usePreferences, type InitialPreferences } from '../preferences';
import { acceptsImages, sameModel } from '../quickEntry';

export function QuickEntryView(initial: InitialPreferences) {
  const prefs = usePreferences(initial);
  const live = useLive({ statusOnly: true });
  const models = useMemo(() => (live.status?.models ?? []).filter((m) => m.type === 'completer'), [live.status?.models]);
  const options = useMemo(() => modelOptions(models), [models]);
  const [picked, setPicked] = useState<GatewayModel | undefined>(prefs.values.chat_model ?? undefined);
  const [text, setText] = useState('');
  const [image, setImage] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const input = useRef<HTMLTextAreaElement>(null);

  // Pin the displayed destination as the model list refreshes. A disappearing
  // local model must never switch an unsent screenshot to a cloud provider.
  const model = picked
    ? models.find((m) => sameModel(picked, m))
    : models[0];
  useEffect(() => {
    if (!picked && model) setPicked(model);
  }, [model, picked]);

  // This window is reused. Pick up changes made in Chat when an empty prompt
  // reopens, without retargeting a draft, a screenshot or a pending selection.
  useEffect(() => {
    if (busy || text || image) return;
    let active = true;
    const refresh = async () => {
      const saved = await api.preferences().catch(() => undefined);
      if (active && saved?.chat_model) setPicked(saved.chat_model);
    };
    window.addEventListener('focus', refresh);
    return () => {
      active = false;
      window.removeEventListener('focus', refresh);
    };
  }, [busy, text, image, picked]);

  const settings = (view: View) => api.showWindow(view).catch((e) => setError(e.message));
  useViewCommand(settings);

  useEffect(() => {
    document.title = 'Quick Entry';
    const focus = () => input.current?.focus();
    const dismiss = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !busy && !e.isComposing) {
        e.preventDefault();
        api.hideQuickEntry().catch((e) => setError(e.message));
      }
    };
    if (!busy) focus();
    window.addEventListener('focus', focus);
    window.addEventListener('keydown', dismiss);
    return () => {
      window.removeEventListener('focus', focus);
      window.removeEventListener('keydown', dismiss);
    };
  }, [busy]);

  const capture = async () => {
    setError(undefined);
    setBusy(true);
    try {
      const selection = await api.captureRegion();
      if (selection === undefined) return; // Escape cancels without replacing the previous image.
      if (typeof selection !== 'string' || !selection.startsWith('data:image/png;base64,')) {
        throw new Error('The screenshot is invalid. Select the area again.');
      }
      await checkImage(selection, 'the screenshot');
      setImage(selection);
    } catch (e) {
      setError((e as Error).message + (image ? ' The previous screenshot is still attached.' : ''));
    } finally {
      setBusy(false);
    }
  };

  const incompatible = !!image && !!model && !acceptsImages(model);
  const canSend = !!model && live.connected && !incompatible && !busy && (!!text.trim() || !!image);
  const submit = async () => {
    if (!model || !canSend) return;
    setBusy(true);
    setError(undefined);
    try {
      prefs.save(rememberModel(model));
      await api.openChat({ text: text.trim(), image, model });
      setText('');
      setImage(undefined);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex h-full flex-col">
      <header className="app-toolbar window-controls-start window-controls-end">
        <h1 className="app-toolbar-title">Quick Entry</h1>
        {models.length ? (
          <Select label="Model" className="w-auto max-w-[55%] truncate" value={model?.id ?? ''} disabled={busy}
            options={model ? options : [{ value: '', label: 'Choose model…' }, ...options]}
            onChange={(id) => {
              const next = models.find((m) => m.id === id);
              if (!next) return;
              setPicked(next);
              prefs.save(rememberModel(next));
              setError(undefined);
              input.current?.focus();
            }}
          />
        ) : live.status && (
          <button type="button" className="btn btn-secondary" onClick={() => settings('models')}>Open Models</button>
        )}
      </header>

      <div className="flex min-h-0 flex-1 items-start gap-3 px-4 pt-2 pb-1">
        {image && (
          <div className="relative h-full max-h-20 w-28 shrink-0 rounded-lg border border-border bg-bg-surface">
            <img src={image} alt="Selected screen area" className="size-full rounded-lg object-contain" />
            <IconButton label="Remove screenshot" className="absolute -top-1.5 -right-1.5 size-5 rounded-full border border-border bg-bg shadow-sm"
              disabled={busy} onClick={() => { setImage(undefined); setError(undefined); input.current?.focus(); }}>
              <X />
            </IconButton>
          </div>
        )}
        <textarea ref={input} aria-label="Message" className="h-full min-w-0 flex-1 resize-none bg-transparent text-[17px] leading-6 outline-none placeholder:text-fg-dim"
          placeholder={image ? 'Ask about this screenshot…' : 'Ask Wingman…'} value={text} disabled={busy}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
              e.preventDefault();
              if (!e.repeat) submit();
            }
          }} />
      </div>

      <div className="max-h-16 overflow-auto px-4 pb-2 text-xs wrap-anywhere text-fg-dim" aria-live="polite">
        {(error || prefs.error) && <div role="alert" className="text-danger">{error || prefs.error}</div>}
        {!live.status ? 'Loading models…'
          : !live.connected ? 'Reconnecting to Wingman…'
          : !models.length ? 'Add a chat model in Models to send a message.'
          : !model ? 'The previous model is unavailable. Choose another model.'
          : incompatible ? 'Choose a vision model or remove the screenshot.'
          : image && model.kind === 'remote' ? `Sending shares this screenshot with ${model.provider}.`
          : null}
      </div>

      <footer className="flex shrink-0 items-center gap-3 border-t border-border-subtle bg-bg-surface px-3 py-2">
        <button type="button" className="btn btn-ghost" disabled={busy} onClick={capture}>
          <Scan /> {image ? 'Replace area' : 'Select area'}
        </button>
        <span className="ml-auto text-xs text-fg-dim">Esc to dismiss</span>
        <button type="button" className="btn btn-primary" title="Send to a new Chat (Enter)" disabled={!canSend} onClick={submit}>
          {busy ? <Spinner /> : <ArrowUp />} Send to Chat
        </button>
      </footer>
    </div>
  );
}
