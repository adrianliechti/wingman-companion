import { useLayoutEffect, useMemo, useRef, useState } from 'react';
import { chat } from '@tanstack/ai';
import { openaiCompatibleText } from '@tanstack/ai-openai/compatible';
import { stream, useChat, type UIMessage } from '@tanstack/ai-react';
import type { GatewayModel } from './api';
import { chatError, failedTurn, removeImages } from './chatAttachments';

const baseURL = new URL('/api/gateway/v1', location.href).href;

export interface FailedMessage {
  model: GatewayModel;
  message?: UIMessage;
  error?: string;
}

/** Keep the same conversation across model changes. Pin each request to
 * the model the user saw when they pressed Send. */
export function useConversation() {
  const request = useRef<{ model: GatewayModel } | undefined>(undefined);
  const connection = useMemo(() => stream((messages, _data, signal, input) => {
    const model = request.current?.model;
    if (!model) throw new Error('Choose a chat model.');
    const abortController = new AbortController();
    signal?.addEventListener('abort', () => abortController.abort(), { once: true });
    return chat({
      adapter: openaiCompatibleText(model.id, {
        baseURL, apiKey: 'wingman', api: 'chat-completions', dangerouslyAllowBrowser: true,
      }),
      messages,
      threadId: input.threadId,
      abortController,
    });
  }), []);

  const [threadId] = useState(() => crypto.randomUUID());
  const { messages, setMessages, sendMessage, isLoading, error, stop, clear } = useChat({ connection, threadId });
  const [failure, setFailure] = useState<FailedMessage>();
  const handled = useRef<Error | undefined>(undefined);

  // useChat appends the user turn before contacting the model. Separate an
  // unanswered turn so that the next send cannot silently retry it.
  useLayoutEffect(() => {
    if (!request.current || !error || isLoading || handled.current === error) return;
    handled.current = error;
    const turn = failedTurn(messages);
    if (turn) setMessages(turn.history);
    setFailure({ error: chatError(error), message: turn?.message, model: request.current.model });
  }, [error, isLoading, messages, setMessages]);

  const send = (model: GatewayModel, text: string, attachments: string[]) => {
    const current = { model };
    request.current = current;
    setFailure(undefined);
    const content = [
      ...attachments.map((url) => ({ type: 'image' as const, source: { type: 'url' as const, value: url } })),
      ...(text ? [{ type: 'text' as const, content: text }] : []),
    ];
    sendMessage(attachments.length ? { content } : text).catch((err: Error) => {
      // Input errors can reject before the client creates a transcript entry.
      if (request.current !== current) return;
      const message: UIMessage = { id: crypto.randomUUID(), role: 'user', parts: content };
      setFailure({ error: chatError(err), model, message });
    });
  };

  const removeImage = (id: string, part: number) => {
    if (failure?.message?.id === id) {
      const [message] = removeImages([failure.message], { id, part });
      setFailure(message ? { model: failure.model, message } : undefined);
    } else {
      setMessages(removeImages(messages, { id, part }));
    }
  };

  return {
    messages, isLoading, failure, send, stop, removeImage,
    removeAllImages: () => setMessages(removeImages(messages)),
    dismissFailure: () => setFailure(undefined),
    clear() {
      request.current = undefined;
      setFailure(undefined);
      clear();
    },
  };
}
