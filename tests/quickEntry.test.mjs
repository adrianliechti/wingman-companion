import assert from 'node:assert/strict';
import test from 'node:test';
import { api } from '../src/api.ts';
import { acceptsImages, keyLabels, matchesEntry, recordShortcut } from '../src/quickEntry.ts';

test('shortcut recording respects the layout and the native modifier names', () => {
  assert.equal(recordShortcut({ key: ' ', code: 'Space', altKey: true }), 'Alt+Space');
  assert.equal(recordShortcut({ key: 'y', code: 'KeyZ', ctrlKey: true, shiftKey: true }), 'Ctrl+Shift+Y');
  assert.equal(recordShortcut({ key: 'Dead', code: 'KeyE', altKey: true }), 'Alt+E');
  assert.equal(recordShortcut({ key: 'F18', metaKey: true, shiftKey: true }), 'Win+Shift+F18');
  assert.deepEqual(keyLabels('Alt+Space', true), ['⌥', 'Space']);
  assert.deepEqual(keyLabels('Ctrl+Alt+Space', false), ['Ctrl', 'Alt', 'Space']);
});

test('plain typing, incomplete shortcuts and unsupported keys are ignored', () => {
  for (const e of [
    { key: 'A', code: 'KeyA' }, { key: 'A', shiftKey: true }, { key: ' ', code: 'Space' },
    { key: 'Control', ctrlKey: true }, { key: 'Escape', altKey: true }, { key: 'F21', metaKey: true },
  ]) assert.equal(recordShortcut(e), undefined);
});

const model = { id: 'local-model', type: 'completer', provider: 'Local', kind: 'local', vision: true };
const message = { text: 'Explain this', image: 'data:image/png;base64,cG5n', model };

test('the original destination and vision support are required for automatic delivery', () => {
  assert(matchesEntry(message, { ...model }));
  assert(matchesEntry({ text: 'Hello', model }, { ...model, vision: false }));
  assert(!matchesEntry(message, undefined));
  for (const change of [
    { id: 'other' }, { provider: 'Other' }, { type: 'renderer' }, { kind: 'remote' }, { vision: false },
  ]) assert(!matchesEntry(message, { ...model, ...change }));
  assert(acceptsImages({ ...model, kind: 'remote', vision: undefined }));
  assert(!acceptsImages({ ...model, kind: 'remote', type: 'renderer' }));
});

test('only a ticket goes in a Chat URL and cancelling capture needs no JSON body', async (t) => {
  const calls = [];
  t.mock.method(globalThis, 'fetch', async (url, opts) => {
    calls.push([url, opts.method, opts.body]);
    return url.endsWith('a%2Fb') ? Response.json(message) : new Response(null, { status: 204 });
  });
  assert.equal(await api.captureRegion(), undefined);
  await api.openChat(message);
  assert.deepEqual(await api.takeMessage('a/b'), message);
  assert.deepEqual(calls, [
    ['/api/quick-entry/capture', 'POST', undefined],
    ['/api/quick-entry/chat', 'POST', JSON.stringify(message)],
    ['/api/quick-entry/chat/a%2Fb', 'POST', undefined],
  ]);
});
