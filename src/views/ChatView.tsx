import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react';
import { chat } from '@tanstack/ai';
import { openaiCompatibleText } from '@tanstack/ai-openai/compatible';
import { stream, useChat, type UIMessage } from '@tanstack/ai-react';
import { ArrowUp, ChevronRight, MessageSquare, Square, SquarePen } from 'lucide-react';
import { api } from '../api';
import { Select } from '../components/ui';
import { useLive } from '../live';

/** The gateway's OpenAI API, served to the app's own pages by the UI server. */
const baseURL = new URL('/api/gateway/v1', location.href).href;

const modelKey = 'wingman.chat.model';

/** A chat window, opened from the menu bar: a simple chat with any model
 * Wingman serves, through its own API. */
export function ChatWindow() {
  const live = useLive();
  const models = useMemo(
    () => (live.status?.models ?? []).filter((m) => m.type === 'completer'),
    [live.status?.models],
  );

  const [picked, setPicked] = useState(() => localStorage.getItem(modelKey) ?? '');
  const model = models.some((m) => m.id === picked) ? picked : (models[0]?.id ?? '');

  // The connection reads the model when a message is sent, so switching
  // models keeps the conversation.
  const modelRef = useRef(model);
  modelRef.current = model;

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
  const { messages, sendMessage, isLoading, stop, clear, error } = useChat({ connection, threadId });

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
        <h1 className="app-toolbar-title">Chat</h1>
        {models.length > 0 && (
          <Select
            className="w-auto max-w-56"
            value={model}
            options={models.map((m) => ({ value: m.id, label: m.id, group: m.kind === 'local' ? 'Local' : m.provider }))}
            onChange={select}
          />
        )}
        <button
          type="button"
          className="btn btn-ghost btn-icon"
          title="New chat"
          aria-label="New chat"
          disabled={messages.length === 0}
          onClick={() => {
            stop();
            clear();
          }}
        >
          <SquarePen />
        </button>
      </header>

      {models.length === 0 ? (
        <NoModels loading={!live.status} />
      ) : (
        <>
          <Messages messages={messages} loading={isLoading} error={error} model={model} />
          <Composer loading={isLoading} onSend={(text) => sendMessage(text)} onStop={stop} />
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
}: {
  messages: ReadonlyArray<UIMessage>;
  loading: boolean;
  error?: Error;
  model: string;
}) {
  const end = useRef<HTMLDivElement>(null);
  const last = messages.at(-1);
  const lastText = last?.parts.map((p) => (p.type === 'text' || p.type === 'thinking' ? p.content : '')).join('');

  useEffect(() => {
    end.current?.scrollIntoView({ block: 'end' });
  }, [messages.length, lastText, error]);

  if (messages.length === 0) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 pb-10 text-center">
        <MessageSquare className="size-6 text-fg-dim" />
        <span className="text-sm font-medium">Chat with {model}</span>
        <span className="max-w-xs text-xs text-fg-dim">
          Messages go through Wingman's API like any other client, so they show up in Activity.
        </span>
      </div>
    );
  }

  const waiting = loading && last?.role === 'user';

  return (
    <div className="flex-1 overflow-y-auto px-5 py-4">
      <div className="mx-auto flex max-w-2xl flex-col gap-4">
        {messages.map((m) => (
          <Message key={m.id} message={m} />
        ))}
        {waiting && <Typing />}
        {error && (
          <div className="selectable rounded-md bg-danger/10 px-3 py-2 text-xs text-danger">{error.message}</div>
        )}
        <div ref={end} />
      </div>
    </div>
  );
}

function Message({ message }: { message: UIMessage }) {
  if (message.role === 'user') {
    const text = message.parts.map((p) => (p.type === 'text' ? p.content : '')).join('');
    return (
      <div className="flex justify-end">
        <div className="selectable max-w-[85%] rounded-2xl rounded-br-md bg-bg-elevated px-3.5 py-2 text-[13px] leading-relaxed whitespace-pre-wrap">
          {text}
        </div>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-2 text-[13px] leading-relaxed">
      {message.parts.map((p, i) => {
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

function Composer({ loading, onSend, onStop }: { loading: boolean; onSend: (text: string) => void; onStop: () => void }) {
  const [text, setText] = useState('');
  const input = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    input.current?.focus();
  }, []);

  // The field grows with its text, up to about eight lines.
  useEffect(() => {
    const el = input.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 180)}px`;
  }, [text]);

  const send = () => {
    const t = text.trim();
    if (!t || loading) return;
    onSend(t);
    setText('');
  };

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      send();
    }
  };

  return (
    <div className="px-5 pt-1 pb-4">
      <div className="mx-auto flex max-w-2xl items-end gap-2 rounded-xl border border-border bg-bg-input py-1.5 pr-1.5 pl-3 focus-within:border-border-strong">
        <textarea
          ref={input}
          rows={1}
          value={text}
          placeholder="Message"
          className="max-h-[180px] min-h-7 flex-1 resize-none bg-transparent py-1 text-[13px] leading-5 text-fg placeholder:text-fg-dim focus:outline-none"
          onChange={(e) => setText(e.target.value)}
          onKeyDown={onKeyDown}
        />
        {loading ? (
          <button type="button" className="btn btn-secondary btn-icon rounded-lg" title="Stop" aria-label="Stop" onClick={onStop}>
            <Square className="fill-current" />
          </button>
        ) : (
          <button
            type="button"
            className="btn btn-primary btn-icon rounded-lg"
            title="Send"
            aria-label="Send"
            disabled={!text.trim()}
            onClick={send}
          >
            <ArrowUp />
          </button>
        )}
      </div>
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
        Put model folders into your models folder, or add an OpenAI, Anthropic or Gemini key.
      </span>
      <button type="button" className="btn btn-primary" onClick={() => api.showWindow('models').catch(() => {})}>
        Open Models
      </button>
    </div>
  );
}
