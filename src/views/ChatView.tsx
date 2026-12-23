import { Activity, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { chat } from '@tanstack/ai';
import { openaiCompatibleText } from '@tanstack/ai-openai/compatible';
import { stream, useChat, type UIMessage } from '@tanstack/ai-react';
import { AudioLines, Boxes, ChevronRight, Download, ImagePlus, MessageSquare, SquarePen } from 'lucide-react';
import { api, type GatewayModel, type View } from '../api';
import { ChatComposer } from '../components/ChatComposer';
import { ReadAloud, SpeechSettings, useSpeechModels, useSpeechOutput, type SpeechOutput } from '../components/Speech';
import { SpeechTool } from '../components/SpeechTool';
import { IconButton, Select, Spinner } from '../components/ui';
import { useImageGeneration } from '../imageGeneration';
import { useLive, useViewCommand } from '../live';

/** The gateway's OpenAI API, served to the app's own pages by the UI server. */
const baseURL = new URL('/api/gateway/v1', location.href).href;

const modelKey = 'wingman.chat.model';
const toolTitles: Record<string, string> = {
  renderer: 'Generate images',
  synthesizer: 'Generate speech',
  transcriber: 'Transcribe audio',
};

function showSettings(view: View) {
  api.showWindow(view).catch((err) => console.error('Could not open Settings', err));
}

/** A chat window, opened from the menu bar: a simple chat with any model
 * Wingman serves, through its own API. */
export function ChatWindow() {
  const live = useLive();
  useViewCommand(showSettings);
  const models = useMemo(() => {
    const all = live.status?.models ?? [];
    // The gateway also registers video generators as renderers.
    return [
      ...all.filter((m) => m.type === 'completer'),
      ...all.filter((m) => m.type === 'renderer' && (m.kind === 'local' || /image|dall-e|nano-banana|flux/i.test(m.id))),
      ...all.filter((m) => m.type === 'synthesizer' || m.type === 'transcriber'),
    ];
  }, [live.status?.models]);

  const [picked, setPicked] = useState(() => localStorage.getItem(modelKey) ?? '');
  const model = models.find((m) => m.id === picked) ?? models[0];
  const generating = model?.type === 'renderer';
  const audioTool = model?.type === 'synthesizer' || model?.type === 'transcriber';
  const speech = useSpeechModels(models);
  const [showSpeech, setShowSpeech] = useState(false);
  const [speechText, setSpeechText] = useState('');
  const [speechDraft, setSpeechDraft] = useState(0);
  const [dictating, setDictating] = useState(false);
  const readAloud = useSpeechOutput(model?.type === 'completer' && !dictating ? speech.synthesizer : undefined, speech.voice);
  useLayoutEffect(() => readAloud.stop, [model?.id, readAloud.stop]);

  // The connection reads the model when a message is sent, so switching
  // models keeps the conversation.
  const modelRef = useRef(model?.id);
  modelRef.current = model?.id;

  const connection = useMemo(
    () =>
      stream((messages, _data, signal, input) => {
        const abortController = new AbortController();
        signal?.addEventListener('abort', () => abortController.abort());

        return chat({
          adapter: openaiCompatibleText(modelRef.current, {
            baseURL,
            apiKey: 'wingman',
            api: 'chat-completions',
            dangerouslyAllowBrowser: true,
          }),
          messages,
          threadId: input.threadId,
          abortController,
        });
      }),
    [],
  );

  const [threadId] = useState(() => crypto.randomUUID());
  const conversation = useChat({ connection, threadId });
  const images = useImageGeneration();
  const { messages, isLoading, stop, clear, error } = generating ? images : conversation;
  const [draft, setDraft] = useState(0);

  // macOS lists each window under its page's title.
  useEffect(() => {
    document.title = 'Chat';
  }, []);

  const select = (id: string) => {
    setPicked(id);
    localStorage.setItem(modelKey, id);
  };

  return (
    <div className="flex h-full flex-col">
      <header className="app-toolbar window-controls-start window-controls-end">
        <h1 className="app-toolbar-title">{toolTitles[model?.type] ?? 'Chat'}</h1>
        {model && (
          <Select
            label="Model"
            className="w-auto max-w-72 truncate"
            value={model.id}
            disabled={!audioTool && isLoading}
            options={models.map((m) => ({
              value: m.id,
              label: m.vision ? `${m.id} · Vision` : m.id,
              group: toolTitles[m.type] ? `${toolTitles[m.type]} · ${m.provider}` : m.provider,
            }))}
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
          disabled={!audioTool && messages.length === 0}
          onClick={() => {
            if (audioTool) {
              setSpeechDraft((n) => n + 1);
              setSpeechText('');
              return;
            }
            readAloud.stop();
            stop();
            clear();
            setDraft((n) => n + 1);
          }}
        >
          <SquarePen />
        </IconButton>
      </header>
      {showSpeech && <SpeechSettings speech={speech} onClose={() => setShowSpeech(false)} />}

      {!model ? (
        <NoModels loading={!live.status} />
      ) : (
        <>
          {audioTool && (
            <SpeechTool key={speechDraft} model={model} preferences={speech} text={speechText} setText={setSpeechText} />
          )}
          {/* Preserve the conversation and its draft while using a standalone speech model. */}
          <Activity mode={audioTool ? 'hidden' : 'visible'}>
            <Messages messages={messages} loading={isLoading} error={error} model={model} speech={readAloud} />
            <ChatComposer
              key={draft}
              model={model}
              transcriber={speech.transcriber}
              onAudioInput={setDictating}
              loading={isLoading}
              hasImages={messages.some((m) => m.role === 'user' && m.parts.some((p) => p.type === 'image'))}
              onSend={(text, attachments, aspect, resolution) => {
                readAloud.stop();
                if (generating) {
                  return images.generate(model.id, text, aspect, resolution);
                }
                if (!attachments.length) return conversation.sendMessage(text);
                return conversation.sendMessage({
                  content: [
                    ...attachments.map((url) => ({ type: 'image' as const, source: { type: 'url' as const, value: url } })),
                    ...(text ? [{ type: 'text' as const, content: text }] : []),
                  ],
                });
              }}
              onStop={stop}
            />
          </Activity>
        </>
      )}
    </div>
  );
}

function Messages({
  messages,
  loading,
  error,
  model,
  speech,
}: {
  messages: ReadonlyArray<UIMessage>;
  loading: boolean;
  error?: Error;
  model: GatewayModel;
  speech: SpeechOutput;
}) {
  const generating = model.type === 'renderer';
  const end = useRef<HTMLDivElement>(null);
  const last = messages.at(-1);
  const lastText = last?.parts.map((p) => (p.type === 'text' || p.type === 'thinking' ? p.content : '')).join('');

  useEffect(() => {
    end.current?.scrollIntoView({ block: 'end' });
  }, [messages.length, lastText, error, generating, loading]);

  if (messages.length === 0) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 pb-10 text-center">
        {generating ? <ImagePlus className="size-6 text-fg-dim" /> : <MessageSquare className="size-6 text-fg-dim" />}
        <span className="text-sm font-medium">{generating ? 'Create an image with' : 'Chat with'} {model.id}</span>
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
            speech={loading && m === last ? undefined : speech}
            onImageLoad={m === last ? () => end.current?.scrollIntoView({ block: 'end' }) : undefined}
          />
        ))}
        {waiting && (generating ? (
          <div role="status" className="flex items-center gap-2 text-xs text-fg-dim"><Spinner /> Generating image…</div>
        ) : <Typing />)}
        {error && (
          <div className="selectable rounded-md bg-danger/10 px-3 py-2 text-xs text-danger">{error.message}</div>
        )}
        <div ref={end} />
      </div>
    </div>
  );
}

function Message({ message, speech, onImageLoad }: { message: UIMessage; speech?: SpeechOutput; onImageLoad?: () => void }) {
  const text = message.parts.map((p) => (p.type === 'text' ? p.content : '')).join('');
  if (message.role === 'user') {
    const images = message.parts.filter((p) => p.type === 'image');
    return (
      <div className="flex justify-end">
        <div className="flex max-w-[85%] flex-col items-end gap-1.5">
          {images.length > 0 && (
            <div className="flex flex-wrap justify-end gap-1.5">
              {images.map(({ source }, i) => (
                <img
                  key={i}
                  src={source.type === 'data' ? `data:${source.mimeType};base64,${source.value}` : source.value}
                  alt={`Attachment ${i + 1}`}
                  onLoad={onImageLoad}
                  className="max-h-40 max-w-60 rounded-xl object-contain"
                />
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
