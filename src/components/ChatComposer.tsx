import { useEffect, useRef, useState, type KeyboardEvent } from 'react';
import { ArrowUp, ImagePlus, Paperclip, Square, X } from 'lucide-react';
import type { GatewayModel } from '../api';
import { ErrorText, Select, Spinner } from './ui';

const imageTypes = ['image/png', 'image/jpeg', 'image/gif'];
const aspects = [
  { value: '1:1', label: 'Square · 1:1' },
  { value: '3:2', label: 'Landscape · 3:2' },
  { value: '2:3', label: 'Portrait · 2:3' },
  { value: '16:9', label: 'Wide · 16:9' },
  { value: '9:16', label: 'Tall · 9:16' },
];
const resolutions = ['0.5K', '1K', '2K'].map((value) => ({ value, label: value }));

interface Attachment {
  name: string;
  url: string;
}

async function readImage(file: File): Promise<Attachment> {
  if (!imageTypes.includes(file.type)) throw new Error('Choose a PNG, JPEG or GIF image.');
  const url = await new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result));
    reader.onerror = () => reject(new Error(`Could not read ${file.name}.`));
    reader.readAsDataURL(file);
  });
  const image = new Image();
  image.src = url;
  try {
    await image.decode();
  } catch {
    throw new Error(`Could not open ${file.name} as an image.`);
  }
  return { name: file.name, url };
}

export function ChatComposer({
  model,
  loading,
  hasImages,
  onSend,
  onStop,
}: {
  model: GatewayModel;
  loading: boolean;
  hasImages: boolean;
  onSend: (text: string, images: string[], aspect: string, resolution?: string) => void;
  onStop: () => void;
}) {
  const [text, setText] = useState('');
  const [attachments, setAttachments] = useState<Attachment[]>([]);
  const [reading, setReading] = useState(false);
  const [error, setError] = useState<string>();
  const [aspect, setAspect] = useState('1:1');
  const [resolution, setResolution] = useState('0.5K');
  const input = useRef<HTMLTextAreaElement>(null);
  const picker = useRef<HTMLInputElement>(null);

  const generating = model.type === 'renderer';
  const vision = !generating && (model.vision || model.kind === 'remote');
  const withImages = hasImages || attachments.length > 0;
  const incompatible = withImages && !vision;
  const canSend = !loading && !reading && !incompatible && (!!text.trim() || attachments.length > 0);

  useEffect(() => {
    input.current?.focus();
    setError(undefined);
  }, [model.id]);

  // The field grows with its text, up to about eight lines.
  useEffect(() => {
    const el = input.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 180)}px`;
  }, [text]);

  const attach = async (files: FileList) => {
    if (!files.length || reading) return;
    if (!vision) {
      setError('Choose a vision model to attach images.');
      return;
    }
    setError(undefined);
    setReading(true);
    try {
      const added = await Promise.all(Array.from(files, readImage));
      setAttachments((current) => [...current, ...added]);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setReading(false);
      input.current?.focus();
    }
  };

  const send = () => {
    if (!canSend) return;
    onSend(text.trim(), attachments.map((a) => a.url), aspect, model.kind === 'local' ? resolution : undefined);
    setText('');
    setAttachments([]);
    setError(undefined);
    input.current?.focus();
  };

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      send();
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
        <ErrorText>{error}</ErrorText>
        {incompatible && (
          <ErrorText>
            {hasImages
              ? 'This chat contains images. Choose a vision model or start a new chat.'
              : 'Remove the attachments or choose a vision model.'}
          </ErrorText>
        )}
        {vision && withImages && model.kind === 'remote' && (
          <span className="hint">Sending shares the images in this chat with {model.provider}.</span>
        )}
        {generating && (
          <div className="flex gap-2">
            <Select label="Aspect ratio" className="w-auto" value={aspect} options={aspects} onChange={setAspect} />
            {model.kind === 'local' && (
              <Select label="Resolution" className="w-auto" value={resolution} options={resolutions} onChange={setResolution} />
            )}
          </div>
        )}
        <div className="rounded-xl border border-border bg-bg-input p-1.5 focus-within:border-border-strong">
          {attachments.length > 0 && (
            <div className="flex gap-2 overflow-x-auto p-1.5">
              {attachments.map((a, i) => (
                <div key={i} className="relative shrink-0">
                  <img className="size-16 rounded-lg object-cover" src={a.url} alt={a.name} title={a.name} />
                  <button
                    type="button"
                    className="absolute -top-1 -right-1 rounded-full border border-border bg-bg p-0.5 hover:bg-bg-hover"
                    aria-label={`Remove ${a.name}`}
                    onClick={() => setAttachments((current) => current.filter((item) => item !== a))}
                  >
                    <X className="size-3" />
                  </button>
                </div>
              ))}
            </div>
          )}
          <div className="flex items-end gap-1.5">
            {vision && (
              <>
                <input
                  ref={picker}
                  type="file"
                  hidden
                  multiple
                  accept={imageTypes.join(',')}
                  onChange={(e) => {
                    if (e.target.files) attach(e.target.files);
                    e.target.value = '';
                  }}
                />
                <button type="button" className="btn btn-ghost btn-icon" title="Attach images" aria-label="Attach images" disabled={reading} onClick={() => picker.current?.click()}>
                  {reading ? <Spinner /> : <Paperclip />}
                </button>
              </>
            )}
            <textarea
              ref={input}
              rows={1}
              value={text}
              placeholder={generating ? 'Describe an image' : 'Message'}
              className={`max-h-[180px] min-h-7 min-w-0 flex-1 resize-none bg-transparent py-1 text-[13px] leading-5 text-fg placeholder:text-fg-dim focus:outline-none ${vision ? '' : 'pl-1.5'}`}
              onChange={(e) => setText(e.target.value)}
              onKeyDown={onKeyDown}
              onPaste={(e) => {
                if (!e.clipboardData.files.length) return;
                e.preventDefault();
                attach(e.clipboardData.files);
              }}
            />
            {loading ? (
              <button type="button" className="btn btn-secondary btn-icon rounded-lg" title="Stop" aria-label="Stop" onClick={onStop}>
                <Square className="fill-current" />
              </button>
            ) : (
              <button type="button" className="btn btn-primary btn-icon rounded-lg" title={action} aria-label={action} disabled={!canSend} onClick={send}>
                {generating ? <ImagePlus /> : <ArrowUp />}
              </button>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
