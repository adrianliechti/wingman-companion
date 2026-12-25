import { useEffect, useLayoutEffect, useRef, useState, type Dispatch, type KeyboardEvent, type SetStateAction } from 'react';
import { ArrowUp, ImagePlus, Mic, Paperclip, Square, X } from 'lucide-react';
import type { GatewayModel } from '../api';
import { isAudioFile } from '../audio';
import { emptyDraft, imageTypes, readImage, type ChatDraft } from '../chatAttachments';
import { modelName } from '../models';
import type { UserPreferences } from '../preferences';
import { acceptsImages } from '../quickEntry';
import { TranscriptionStatus, useTranscription } from './Transcription';
import { ErrorText, IconButton, Select, Spinner } from './ui';

const aspects = [
  { value: '1:1', label: 'Square · 1:1' },
  { value: '3:2', label: 'Landscape · 3:2' },
  { value: '2:3', label: 'Portrait · 2:3' },
  { value: '16:9', label: 'Wide · 16:9' },
  { value: '9:16', label: 'Tall · 9:16' },
];
const resolutions = ['0.5K', '1K', '2K'].map((value) => ({ value, label: value }));

export function ChatComposer({
  draft,
  setDraft,
  preferences,
  model,
  transcriber,
  onInputBusy,
  loading,
  hasImages,
  onRemoveImages,
  onSend,
  onStop,
}: {
  draft: ChatDraft;
  setDraft: Dispatch<SetStateAction<ChatDraft>>;
  preferences: UserPreferences;
  model: GatewayModel;
  transcriber?: GatewayModel;
  onInputBusy: (active: boolean) => void;
  loading: boolean;
  hasImages: boolean;
  onRemoveImages: () => void;
  onSend: (text: string, images: string[], aspect: string, resolution?: string) => void;
  onStop: () => void;
}) {
  const { text, attachments } = draft;
  const pendingFiles = useRef<AbortController | null>(null);
  const [reading, setReading] = useState(false);
  const [error, setError] = useState<string>();
  const aspect = aspects.find((o) => o.value === preferences.values.aspect)?.value ?? '1:1';
  const resolution = resolutions.find((o) => o.value === preferences.values.resolution)?.value ?? '0.5K';
  const input = useRef<HTMLTextAreaElement>(null);
  const picker = useRef<HTMLInputElement>(null);
  const dictation = useTranscription(transcriber, (transcript) => {
    setDraft((current) => ({
      ...current,
      text: current.text + (current.text && !/\s$/.test(current.text) ? ' ' : '') + transcript,
    }));
    input.current?.focus();
  });
  useLayoutEffect(() => dictation.cancel, [model.id, dictation.cancel]);
  const dictating = !!dictation.input;
  useLayoutEffect(() => {
    if (!dictating && !reading) return;
    onInputBusy(true);
    return () => onInputBusy(false);
  }, [dictating, reading, onInputBusy]);

  const generating = model.type === 'renderer';
  const vision = acceptsImages(model);
  const attachLabel = vision
    ? transcriber ? 'Attach images or transcribe audio' : 'Attach images'
    : 'Transcribe audio file';
  const withImages = hasImages || attachments.length > 0;
  const incompatible = withImages && !vision;
  const canSend = !loading && !reading && !dictating && !incompatible && (!!text.trim() || attachments.length > 0);

  useLayoutEffect(() => {
    input.current?.focus();
    setError(undefined);
    setReading(false);
    return () => {
      pendingFiles.current?.abort();
      pendingFiles.current = null;
    };
  }, [model.id, model.provider, model.kind]);

  // The field grows with its text, up to about eight lines.
  useEffect(() => {
    const el = input.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 180)}px`;
  }, [text]);

  const attach = async (files: FileList) => {
    if (!files.length || reading || dictating) return;
    setError(undefined);
    if (transcriber && Array.from(files).some(isAudioFile)) {
      dictation.choose(files);
      return;
    }
    if (!vision) {
      setError('Choose a vision model to attach images.');
      return;
    }
    const job = new AbortController();
    pendingFiles.current = job;
    setReading(true);
    const results = await Promise.allSettled(Array.from(files, readImage));
    if (job.signal.aborted) return;
    pendingFiles.current = null;
    const added = results.flatMap((r) => r.status === 'fulfilled' ? [r.value] : []);
    if (added.length) setDraft((current) => ({ ...current, attachments: [...current.attachments, ...added] }));
    const failed = results.find((r) => r.status === 'rejected');
    if (failed) setError(failed.reason.message);
    setReading(false);
    input.current?.focus();
  };

  const remove = (index: number) => {
    setDraft((current) => ({ ...current, attachments: current.attachments.filter((_, i) => i !== index) }));
    setError(undefined);
    input.current?.focus();
  };

  const send = () => {
    if (!canSend) return;
    dictation.cancel();
    onSend(text.trim(), attachments.map((a) => a.url), aspect, model.kind === 'local' ? resolution : undefined);
    setDraft(emptyDraft);
    setError(undefined);
    input.current?.focus();
  };

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      if (!e.repeat) send();
    }
  };

  const action = generating ? 'Generate image' : 'Send';
  return (
    <div
      className="px-5 pt-1 pb-4"
      onDragOver={(e) => {
        if (e.dataTransfer.types.includes('Files')) e.preventDefault();
      }}
      onDrop={(e) => {
        if (!e.dataTransfer.files.length) return;
        e.preventDefault();
        attach(e.dataTransfer.files);
      }}
    >
      <div className="mx-auto flex max-w-2xl flex-col gap-2">
        {error && <div role="alert" className="wrap-anywhere"><ErrorText>{error}</ErrorText></div>}
        <TranscriptionStatus job={dictation} />
        {withImages && (incompatible || model.kind === 'remote') && (
          <div className="flex items-center gap-2 text-xs">
            <span className={incompatible ? 'text-danger' : 'text-fg-dim'}>
              {incompatible
                ? 'Remove the images or choose a vision model.'
                : `Sending shares the images in this chat with ${model.provider}.`}
            </span>
            {hasImages && (
              <button type="button" className="btn btn-secondary ml-auto" disabled={loading || reading}
                onClick={() => {
                  onRemoveImages();
                  setError(undefined);
                  input.current?.focus();
                }}>
                Remove chat images
              </button>
            )}
          </div>
        )}
        {generating && (
          <div className="flex gap-2">
            <Select label="Aspect ratio" className="w-auto" value={aspect} options={aspects} onChange={(aspect) => preferences.save({ aspect })} />
            {model.kind === 'local' && (
              <Select label="Resolution" className="w-auto" value={resolution} options={resolutions} onChange={(resolution) => preferences.save({ resolution })} />
            )}
          </div>
        )}
        <div className="rounded-xl border border-border bg-bg-input p-1.5 focus-within:border-border-strong">
          {attachments.length > 0 && (
            <div className="flex gap-2 overflow-x-auto p-1.5">
              {attachments.map((a, i) => (
                <div key={i} className="relative shrink-0">
                  <img className="size-16 rounded-lg bg-bg-surface object-contain" src={a.url} alt={a.name} title={a.name} />
                  <button
                    type="button"
                    className="absolute -top-1 -right-1 rounded-full border border-border bg-bg p-0.5 hover:bg-bg-hover"
                    aria-label={`Remove ${a.name}`}
                    title={`Remove ${a.name}`}
                    onClick={() => remove(i)}
                  >
                    <X className="size-3" />
                  </button>
                </div>
              ))}
            </div>
          )}
          <div className="flex items-end gap-1.5">
            {(vision || transcriber) && (
              <>
                <input
                  ref={picker}
                  type="file"
                  hidden
                  multiple={!!vision}
                  accept={[...(vision ? imageTypes : []), ...(transcriber ? ['audio/*'] : [])].join(',')}
                  onChange={(e) => {
                    if (e.target.files) attach(e.target.files);
                    e.target.value = '';
                  }}
                />
                <IconButton label={attachLabel} disabled={reading || dictating} onClick={() => picker.current?.click()}>
                  {reading ? <Spinner /> : <Paperclip />}
                </IconButton>
              </>
            )}
            <textarea
              ref={input}
              rows={1}
              value={text}
              placeholder={generating ? 'Describe an image' : 'Message'}
              className={`max-h-[180px] min-h-7 min-w-0 flex-1 resize-none bg-transparent py-1 text-[13px] leading-5 text-fg placeholder:text-fg-dim focus:outline-none ${vision || transcriber ? '' : 'pl-1.5'}`}
              onChange={(e) => {
                const text = e.target.value;
                setDraft((current) => ({ ...current, text }));
              }}
              onKeyDown={onKeyDown}
              onPaste={(e) => {
                if (!e.clipboardData.files.length) return;
                e.preventDefault();
                attach(e.clipboardData.files);
              }}
            />
            {transcriber && !dictating && (
              <IconButton
                label="Dictate"
                title={`Dictate with ${modelName(transcriber.id)} · ${transcriber.provider}`}
                disabled={reading}
                onClick={() => { setError(undefined); dictation.record(); }}
              >
                <Mic />
              </IconButton>
            )}
            {loading ? (
              <IconButton className="btn-secondary rounded-lg" label="Stop" onClick={onStop}>
                <Square className="fill-current" />
              </IconButton>
            ) : (
              <IconButton className="btn-primary rounded-lg" label={action} disabled={!canSend} onClick={send}>
                {generating ? <ImagePlus /> : <ArrowUp />}
              </IconButton>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
