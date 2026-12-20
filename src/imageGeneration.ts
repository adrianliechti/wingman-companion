import { useEffect, useRef, useState } from 'react';
import type { UIMessage } from '@tanstack/ai-react';
import { api } from './api';

/** Image prompts are independent. Keep them and the resulting images out of
 * the history sent to chat models when switching back to a conversation. */
export function useImageGeneration() {
  const [messages, setMessages] = useState<UIMessage[]>([]);
  const [error, setError] = useState<Error>();
  const [isLoading, setLoading] = useState(false);
  const pending = useRef<AbortController | null>(null);

  useEffect(() => () => pending.current?.abort(), []);

  const stop = () => {
    pending.current?.abort();
    pending.current = null;
    setLoading(false);
  };

  const clear = () => {
    stop();
    setMessages([]);
    setError(undefined);
  };

  const generate = async (model: string, prompt: string, aspect: string, resolution?: string) => {
    if (pending.current) return;
    const controller = new AbortController();
    pending.current = controller;
    setLoading(true);
    setError(undefined);
    const id = crypto.randomUUID();
    setMessages((prev) => [...prev, { id, role: 'user', parts: [{ type: 'text', content: prompt }] }]);
    try {
      const source = await api.generateImage(model, prompt, aspect, resolution, controller.signal);
      if (controller.signal.aborted) return;
      setMessages((prev) => [
        ...prev,
        {
          id: crypto.randomUUID(),
          role: 'assistant',
          name: model,
          parts: [{ type: 'image', source }],
        },
      ]);
    } catch (e) {
      if (!controller.signal.aborted) setError(e as Error);
    } finally {
      if (pending.current === controller) {
        pending.current = null;
        setLoading(false);
      }
    }
  };

  return { messages, isLoading, error, generate, stop, clear };
}
