import type { UIMessage } from '@tanstack/ai-react';

export interface Attachment {
  name: string;
  url: string;
}

export interface ChatDraft {
  text: string;
  attachments: Attachment[];
}

export const emptyDraft: ChatDraft = { text: '', attachments: [] };

export function imageURL(part: Extract<UIMessage['parts'][number], { type: 'image' }>) {
  const { source } = part;
  return source.type === 'data' ? `data:${source.mimeType};base64,${source.value}` : source.value;
}

export function messageDraft(message: UIMessage): ChatDraft {
  return {
    text: message.parts.map((part) => part.type === 'text' ? part.content : '').join(''),
    attachments: message.parts.filter((part) => part.type === 'image').map((part, i) => ({
      name: `Attachment ${i + 1}`, url: imageURL(part),
    })),
  };
}

// Remove by part index. Identical files can be attached more than once.
// Keep the order of the conversation when a user turn contained only images.
export function removeImages(messages: ReadonlyArray<UIMessage>, target?: { id: string; part: number }): UIMessage[] {
  return messages.flatMap((message, index) => {
    if (message.role !== 'user' || (target && target.id !== message.id)) return [message];
    const parts = message.parts.filter((p, i) => p.type !== 'image' || (target && target.part !== i));
    if (parts.length === message.parts.length) return [message];
    if (!parts.some((p) => p.type !== 'text' || p.content.trim())) {
      if (index === messages.length - 1) return [];
      return [{ ...message, parts: [{ type: 'text', content: '[Image removed]' }] }];
    }
    return [{ ...message, parts }];
  });
}

// The provider can echo a whole data URL in an error. Keep image data out of
// the alert, even when the provider returns a very large response.
export function chatError(error: unknown) {
  const message = error instanceof Error ? String(error.message).trim() : typeof error === 'string' ? error.trim() : '';
  if (/^413\b|image exceeds pixel budget/i.test(message)) {
    return 'The request is too large. Remove an image or use a smaller selection.';
  }
  const detail = message.replace(/^[45]\d\d\s+/, '').replace(/data:image\/[^\s"']+/gi, '[image]');
  if (!detail) return 'The model did not return a response. Try again.';
  return detail.length > 500 ? detail.slice(0, 500) + '…' : detail;
}

// An unanswered turn is only a candidate for an explicit retry. Leaving
// it in the client history would upload a rejected image again on every send.
export function failedTurn(messages: ReadonlyArray<UIMessage>) {
  let index = messages.length - 1;
  while (index >= 0 && messages[index].role !== 'user') index--;
  if (index < 0) return;
  const replies = messages.slice(index + 1);
  if (replies.some((m) => m.parts.some((p) =>
    p.type === 'text' || p.type === 'thinking' ? !!p.content.trim() : true,
  ))) return;
  return { history: messages.slice(0, index), message: messages[index] };
}

export async function checkImage(url: string, name: string) {
  const image = new Image();
  image.src = url;
  try {
    await image.decode();
    if (!image.naturalWidth || !image.naturalHeight) throw new Error();
  } catch {
    throw new Error(`Could not open ${name}. Try a different image.`);
  }
}

export async function readImage(file: File): Promise<Attachment> {
  if (!imageTypes.includes(file.type)) throw new Error('Choose a PNG, JPEG or GIF image.');
  const url = await new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result));
    reader.onerror = reader.onabort = () => reject(new Error(`Could not read ${file.name}.`));
    reader.readAsDataURL(file);
  });
  await checkImage(url, file.name);
  return { name: file.name, url };
}

export const imageTypes = ['image/png', 'image/jpeg', 'image/gif'];
