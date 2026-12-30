import { Activity, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import type { UIMessage } from '@tanstack/ai-react';
import { AudioLines, Boxes, ChevronRight, Download, ImagePlus, MessageSquare, RotateCcw, SquarePen, X } from 'lucide-react';
import { api, type GatewayModel, type QuickMessage, type View } from '../api';
import { emptyDraft, imageURL, messageDraft, type ChatDraft } from '../chatAttachments';
import { ChatComposer } from '../components/ChatComposer';
import { ReadAloud, SpeechSettings, useSpeechModels, useSpeechOutput, type SpeechOutput } from '../components/Speech';
import { SpeechTool } from '../components/SpeechTool';
import { ErrorText, IconButton, Select, Spinner } from '../components/ui';
import { useConversation, type FailedMessage } from '../conversation';
import { useImageGeneration } from '../imageGeneration';
import { useLive, useViewCommand } from '../live';
import { modelName, modelOptions, rememberModel } from '../models';
import { usePreferences, type InitialPreferences } from '../preferences';
import { acceptsImages, matchesEntry, sameModel } from '../quickEntry';

function showSettings(view: View) {
  api.showWindow(view).catch((err) => console.error('Could not open Settings', err));
}

/** A chat window, opened from the menu bar: a simple chat with any model
 * Wingman serves, through its own API. */
export function ChatWindow({ entry, warning, ...initial }: InitialPreferences & { entry?: QuickMessage; warning?: string }) {
  const prefs = usePreferences(initial);
  const live = useLive();
  useViewCommand(showSettings);
  const [pending, setPending] = useState(entry);
  const [draft, setDraft] = useState<ChatDraft>(emptyDraft);
  const [draftKey, setDraftKey] = useState(0);
  const [notice, setNotice] = useState(warning);
  const models = useMemo(() => {
    const all = live.status?.models ?? [];
    if (pending || notice) return all.filter((m) => m.type === 'completer');
    // The gateway also registers video generators as renderers.
    return [
      ...all.filter((m) => m.type === 'completer'),
      ...all.filter((m) => m.type === 'renderer' && (m.kind === 'local' || /image|dall-e|nano-banana|flux/i.test(m.id))),
      ...all.filter((m) => m.type === 'synthesizer' || m.type === 'transcriber'),
    ];
  }, [live.status?.models, pending, notice]);
  const options = useMemo(() => modelOptions(models), [models]);

  const [picked, setPicked] = useState(entry?.model ?? prefs.values.tool_model ?? prefs.values.chat_model);
  const model = models.find((m) => picked && sameModel(picked, m)) ??
    models.find((m) => prefs.values.chat_model && sameModel(prefs.values.chat_model, m)) ?? models[0];
  const generating = model?.type === 'renderer';
  const audioTool = model?.type === 'synthesizer' || model?.type === 'transcriber';
  const speech = useSpeechModels(models, prefs);
  const [showSpeech, setShowSpeech] = useState(false);
  const [speechText, setSpeechText] = useState('');
  const [speechDraft, setSpeechDraft] = useState(0);
  const [inputBusy, setInputBusy] = useState(false);
  const readAloud = useSpeechOutput(model?.type === 'completer' && !inputBusy ? speech.synthesizer : undefined, speech.voice(speech.synthesizer));
  useLayoutEffect(() => readAloud.stop, [model?.id, readAloud.stop]);

  const conversation = useConversation();
  const images = useImageGeneration();
  const { messages, isLoading, stop, clear } = generating ? images : conversation;
  const failure = generating ? undefined : conversation.failure;
  const hasImages = messages.some((m) => m.role === 'user' && m.parts.some((p) => p.type === 'image'));

  const send = (text: string, attachments: string[]) => {
    if (!model) return;
    readAloud.stop();
    setNotice(undefined);
    prefs.save(rememberModel(model));
    conversation.send(model, text, attachments);
  };

  const started = useRef(false);
  useEffect(() => {
    if (!pending || !live.status || started.current) return;
    started.current = true;
    setPending(undefined);
    if (!matchesEntry(pending, model)) {
      setDraft({
        text: pending.text,
        attachments: pending.image ? [{ name: 'Screenshot', url: pending.image }] : [],
      });
      setNotice('The selected model is no longer available. Review your draft and choose a model before sending.');
      return;
    }
    // Quick Entry already saved this choice. A delayed handoff must not
    // overwrite a newer selection made in another window.
    conversation.send(model, pending.text, pending.image ? [pending.image] : []);
  }, [pending, live.status, model]);

  // macOS lists each window under its page's title.
  useEffect(() => {
    document.title = 'Chat';
  }, []);

  const select = (id: string) => {
    const next = models.find((m) => m.id === id);
    if (!next) return;
    setPicked(next);
    setNotice(undefined);
    prefs.save(rememberModel(next));
  };

  return (
    <div className="flex h-full flex-col">
      <header className="app-toolbar window-controls-start window-controls-end">
        <h1 className="app-toolbar-title">Chat</h1>
        {model && (
          <Select
            label="Model"
            className="w-auto max-w-72 truncate"
            value={model.id}
            disabled={!audioTool && isLoading}
            options={options}
            onChange={select}
          />
        )}
        {!audioTool && (speech.transcriber || (!generating && speech.synthesizer)) && (
          <IconButton label="Speech settings" aria-haspopup="dialog" onClick={() => setShowSpeech(true)}>
            <AudioLines />
          </IconButton>
        )}
        <IconButton
          label={audioTool ? 'Clear speech workspace' : 'New chat'}
          disabled={!audioTool && messages.length === 0 && !notice && !failure && !draft.text && !draft.attachments.length}
          onClick={() => {
            if (audioTool) {
              setSpeechDraft((n) => n + 1);
              setSpeechText('');
              return;
            }
            readAloud.stop();
            stop();
            clear();
            setNotice(undefined);
            setDraft(emptyDraft);
            setDraftKey((n) => n + 1);
          }}
        >
          <SquarePen />
        </IconButton>
      </header>
      {showSpeech && <SpeechSettings speech={speech} onClose={() => setShowSpeech(false)} />}
      {(notice || prefs.error) && <div role="alert" className="mx-5"><ErrorText>{notice || prefs.error}</ErrorText></div>}

      {pending ? (
        <div className="m-auto"><Spinner /></div>
      ) : !model ? (
        <NoModels loading={!live.status} />
      ) : (
        <>
          {audioTool && (
            <SpeechTool key={speechDraft} model={model} preferences={speech} text={speechText} setText={setSpeechText} />
          )}
          {/* Preserve the conversation and its draft while using a standalone speech model. */}
          <Activity mode={audioTool ? 'hidden' : 'visible'}>
            <Messages
              messages={messages} loading={isLoading} model={model} speech={readAloud}
              onRemoveImage={conversation.removeImage}
              feedback={generating ? images.error && <ErrorText>{images.error.message}</ErrorText> : failure && (
                <FailedPrompt
                  failure={failure} model={model} hasImages={hasImages}
                  canEdit={!draft.text && !draft.attachments.length && !inputBusy}
                  onRemoveImage={conversation.removeImage}
                  onDismiss={conversation.dismissFailure}
                  onEdit={(draft) => {
                    setDraft(draft);
                    setDraftKey((n) => n + 1);
                    conversation.dismissFailure();
                  }}
                  onRetry={send}
                />
              )}
            />
            <ChatComposer
              key={draftKey}
              draft={draft}
              setDraft={setDraft}
              model={model}
              transcriber={speech.transcriber}
              onInputBusy={setInputBusy}
              preferences={prefs}
              loading={isLoading}
              hasImages={hasImages}
              onRemoveImages={conversation.removeAllImages}
              onSend={(text, attachments, aspect, resolution) => {
                if (!generating) return send(text, attachments);
                readAloud.stop();
                prefs.save(rememberModel(model));
                return images.generate(model.id, text, aspect, resolution);
              }}
              onStop={stop}
            />
          </Activity>
        </>
      )}
    </div>
  );
}

function FailedPrompt({ failure, model, hasImages, canEdit, onRemoveImage, onDismiss, onEdit, onRetry }: {
  failure: FailedMessage;
  model: GatewayModel;
  hasImages: boolean;
  canEdit: boolean;
  onRemoveImage: (id: string, part: number) => void;
  onDismiss: () => void;
  onEdit: (draft: ChatDraft) => void;
  onRetry: (text: string, attachments: string[]) => void;
}) {
  const { message, error } = failure;
  const canRetry = sameModel(failure.model, model) &&
    (acceptsImages(model) || (!hasImages && !message?.parts.some((p) => p.type === 'image')));
  return (
    <>
      {message && <Message message={message} onRemoveImage={onRemoveImage} />}
      <div className={`rounded-lg border px-3 py-2 text-xs ${error ? 'border-danger/20 bg-danger/5' : 'border-border bg-bg-surface'}`}>
        {error ? (
          <div role="alert" className="selectable wrap-anywhere text-danger">{error}</div>
        ) : <div role="status">Image removed. The edited message is ready to send.</div>}
        <div className="mt-1.5 flex items-center justify-end gap-1">
          {message && (
            <>
              <span className="mr-auto text-fg-muted">Excluded from follow-ups.</span>
              <button className="btn btn-ghost" type="button" disabled={!canEdit}
                title={canEdit ? 'Edit in the composer' : 'Finish your current draft first'}
                onClick={() => onEdit(messageDraft(message))}>
                <SquarePen /> Edit
              </button>
              {canRetry && (
                <button className="btn btn-secondary" type="button" onClick={() => {
                  const { text, attachments } = messageDraft(message);
                  onRetry(text, attachments.map((a) => a.url));
                }}>
                  <RotateCcw /> Retry
                </button>
              )}
            </>
          )}
          <IconButton label={message ? 'Discard failed message' : 'Dismiss error'} onClick={onDismiss}><X /></IconButton>
        </div>
      </div>
    </>
  );
}

function Messages({
  messages,
  loading,
  feedback,
  onRemoveImage,
  model,
  speech,
}: {
  messages: ReadonlyArray<UIMessage>;
  loading: boolean;
  feedback?: ReactNode;
  onRemoveImage: (id: string, part: number) => void;
  model: GatewayModel;
  speech: SpeechOutput;
}) {
  const generating = model.type === 'renderer';
  const end = useRef<HTMLDivElement>(null);
  const last = messages.at(-1);
  const lastText = last?.parts.map((p) => (p.type === 'text' || p.type === 'thinking' ? p.content : '')).join('');

  useEffect(() => {
    end.current?.scrollIntoView({ block: 'end' });
  }, [messages.length, lastText, generating, loading, !!feedback]);

  if (messages.length === 0 && !loading && !feedback) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 pb-10 text-center">
        {generating ? <ImagePlus className="size-6 text-fg-dim" /> : <MessageSquare className="size-6 text-fg-dim" />}
        <span className="text-sm font-medium">{generating ? 'Create an image with' : 'Chat with'} {modelName(model.id)}</span>
        <span className="max-w-xs text-xs text-fg-dim">
          {generating
            ? 'Describe what you want to see. Each prompt creates a new image.'
            : model.vision
              ? 'Attach or paste images to ask a question.'
              : "Messages go through Wingman's API. You can review requests in General."}
        </span>
      </div>
    );
  }

  const waiting = loading && last?.role === 'user';

  return (
    <div className="flex-1 overflow-y-auto px-5 py-4">
      <div className="mx-auto flex max-w-2xl flex-col gap-4">
        {messages.map((m) => (
          <Message
            key={m.id}
            message={m}
            onRemoveImage={loading ? undefined : onRemoveImage}
            speech={loading && m === last ? undefined : speech}
            onImageLoad={m === last ? () => end.current?.scrollIntoView({ block: 'end' }) : undefined}
          />
        ))}
        {waiting && (generating ? (
          <div role="status" className="flex items-center gap-2 text-xs text-fg-dim"><Spinner /> Generating image…</div>
        ) : <Typing />)}
        {feedback}
        <div ref={end} />
      </div>
    </div>
  );
}

function Message({ message, speech, onImageLoad, onRemoveImage }: {
  message: UIMessage;
  speech?: SpeechOutput;
  onImageLoad?: () => void;
  onRemoveImage?: (id: string, part: number) => void;
}) {
  const text = message.parts.map((p) => (p.type === 'text' ? p.content : '')).join('');
  if (message.role === 'user') {
    const images = message.parts.flatMap((part, index) => part.type === 'image' ? [{ part, index }] : []);
    return (
      <div className="flex justify-end">
        <div className="flex max-w-[85%] flex-col items-end gap-1.5">
          {images.length > 0 && (
            <div className="flex flex-wrap justify-end gap-1.5">
              {images.map(({ part, index }, i) => (
                <div key={index} className="relative">
                  <img src={imageURL(part)} alt={`Attachment ${i + 1}`} onLoad={onImageLoad}
                    className="max-h-40 max-w-60 rounded-xl border border-border-subtle object-contain" />
                  <IconButton label={`Remove image ${i + 1}`}
                    title={onRemoveImage ? 'Remove image from this chat and future requests' : 'Stop the reply before removing an image'}
                    className="absolute -top-1.5 -right-1.5 size-5 rounded-full border border-border bg-bg shadow-sm"
                    disabled={!onRemoveImage} onClick={() => onRemoveImage?.(message.id, index)}>
                    <X />
                  </IconButton>
                </div>
              ))}
            </div>
          )}
          {text && (
            <div className="selectable max-w-full rounded-2xl rounded-br-md bg-bg-elevated px-3.5 py-2 text-[13px] leading-relaxed whitespace-pre-wrap wrap-anywhere">
              {text}
            </div>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-2 text-[13px] leading-relaxed">
      {message.parts.map((p, i) => {
        if (p.type === 'image' && p.source.type === 'url') {
          const format = p.source.mimeType?.split('/')[1] ?? 'png';
          return (
            <figure key={i} className="w-fit max-w-full">
              <img
                className="max-h-[min(60vh,100vh-16rem)] rounded-xl bg-bg-surface object-contain"
                src={p.source.value}
                alt="Generated image"
                onLoad={onImageLoad}
              />
              <figcaption className="mt-1 flex items-center justify-between gap-2 text-xs text-fg-dim">
                <span className="truncate">{message.name}</span>
                <a
                  className="btn btn-ghost btn-icon"
                  title={`Save ${format.toUpperCase()}`}
                  aria-label={`Save ${format.toUpperCase()}`}
                  href={p.source.value}
                  download={`wingman-${message.id}.${format}`}
                >
                  <Download />
                </a>
              </figcaption>
            </figure>
          );
        }
        if (p.type === 'thinking') {
          return p.content.trim() ? <Thinking key={i} text={p.content} /> : null;
        }
        if (p.type === 'text') {
          return (
            <div key={i} className="selectable whitespace-pre-wrap">
              {p.content}
            </div>
          );
        }
        return null;
      })}
      {message.role === 'assistant' && speech && <ReadAloud speech={speech} id={message.id} text={text.trim()} />}
    </div>
  );
}

function Thinking({ text }: { text: string }) {
  return (
    <details className="group text-xs text-fg-dim">
      <summary className="flex cursor-default list-none items-center gap-1 select-none hover:text-fg-muted">
        <ChevronRight className="size-3 transition-transform group-open:rotate-90" />
        Thinking
      </summary>
      <div className="selectable mt-1 border-l-2 border-border-subtle pl-3 whitespace-pre-wrap">{text}</div>
    </details>
  );
}

function Typing() {
  return (
    <div className="flex gap-1 py-1" aria-label="Waiting for the reply">
      {[0, 150, 300].map((delay) => (
        <span
          key={delay}
          className="size-1.5 animate-pulse rounded-full bg-fg-dim"
          style={{ animationDelay: `${delay}ms` }}
        />
      ))}
    </div>
  );
}

function NoModels({ loading }: { loading: boolean }) {
  if (loading) {
    return <div className="flex-1" />;
  }

  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-3 px-6 pb-10 text-center">
      <span className="text-sm font-medium">No models to chat with</span>
      <span className="max-w-sm text-xs text-fg-dim">
        Open Models to download a local model or connect a cloud provider.
      </span>
      <IconButton className="btn-primary" label="Open Models" onClick={() => showSettings('models')}>
        <Boxes />
      </IconButton>
    </div>
  );
}
