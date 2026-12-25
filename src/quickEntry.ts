import type { GatewayModel, QuickMessage } from './api';

export const platform = (globalThis as { shell?: { platform?: string } }).shell?.platform;

export function acceptsImages(model: GatewayModel) {
  return model.type === 'completer' && (!!model.vision || model.kind === 'remote');
}

// A model may disappear or change provider as the Chat window loads. Never
// automatically send a prompt or screenshot to a fallback model.
export function sameModel(picked: GatewayModel, model: GatewayModel) {
  return model.type === picked.type && model.id === picked.id &&
    model.provider === picked.provider && model.kind === picked.kind;
}

export function matchesEntry(entry: QuickMessage, model?: GatewayModel) {
  return model?.type === 'completer' && sameModel(entry.model, model) && (!entry.image || acceptsImages(model));
}

type Key = Pick<KeyboardEvent, 'key' | 'code' | 'ctrlKey' | 'altKey' | 'shiftKey' | 'metaKey'>;

export function recordShortcut(event: Key): string | undefined {
  const { key, code, altKey, ctrlKey, shiftKey, metaKey } = event;
  if (!altKey && !ctrlKey && !metaKey) return;
  // Prefer the layout's letter. Option on macOS can produce a symbol or a
  // dead key, in which case the physical key is all the web view exposes.
  let name: string;
  if (code === 'Space' || key === ' ') name = 'Space';
  else if (/^[a-z0-9]$/i.test(key)) name = key.toUpperCase();
  else if (/^F([1-9]|1[0-9]|20)$/.test(key)) name = key;
  else if (/^Key[A-Z]$|^Digit[0-9]$/.test(code)) name = code.slice(-1);
  else return;
  return [ctrlKey && 'Ctrl', altKey && 'Alt', metaKey && 'Win', shiftKey && 'Shift', name].filter(Boolean).join('+');
}

export function keyLabels(shortcut: string, mac = platform === 'macos') {
  const symbols: Record<string, string> = { Ctrl: '⌃', Alt: '⌥', Win: '⌘', Shift: '⇧' };
  return shortcut.split('+').map((key) => mac ? symbols[key] ?? key : key);
}
