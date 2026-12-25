import assert from 'node:assert/strict';
import test from 'node:test';
import { api } from '../src/api.ts';
import { modelName, modelOptions, rememberModel } from '../src/models.ts';

const local = { id: 'qwen4-35b-a3b', type: 'completer', kind: 'local', provider: 'Local', vision: true };
const remote = { id: 'openai.gpt-5-2', type: 'completer', kind: 'remote', provider: 'OpenAI' };

test('compact names preserve version numbers, parameter counts and acronyms', () => {
  for (const [id, name] of Object.entries({
    'qwen4-35b-a3b': 'Qwen 4 35B A3B',
    'qwen3.8-omni-flash': 'Qwen 3.8 Omni Flash',
    'gemma-4-26b': 'Gemma 4 26B',
    'deepseek-v4-pro': 'DeepSeek V4 Pro',
    'eu.anthropic.claude-sonnet-4-5-20251001': 'Claude Sonnet 4.5',
    'openai.gpt-5-2': 'GPT 5.2',
    'google.gemini-3-pro': 'Google Gemini 3 Pro',
    'gpt-4o-mini-tts': 'GPT 4o Mini TTS',
    'nemotron-3.5-super-vl': 'Nemotron 3.5 Super VL',
    'o3-mini': 'o3 Mini',
  })) assert.equal(modelName(id), name);
});

test('model picker groups only by provider and keeps attributes out of display names', () => {
  const tool = { ...local, type: 'synthesizer', id: 'chatterbox' };
  const models = [remote, tool, local];
  assert.deepEqual(modelOptions(models), [
    { value: local.id, group: 'Local', label: 'Qwen 4 35B A3B' },
    { value: tool.id, group: 'Local', label: 'Chatterbox' },
    { value: remote.id, group: 'OpenAI', label: 'GPT 5.2' },
  ]);
  assert.equal(models[0], remote);
});

test('snapshot dates distinguish otherwise identical picker names within a provider', () => {
  const one = { ...remote, id: 'gpt-4o-2026-02-10' };
  const two = { ...remote, id: 'gpt-4o-2026-04-15' };
  assert.equal(modelOptions([one])[0].label, 'GPT 4o');
  assert.deepEqual(modelOptions([one, two]).map((o) => o.label), ['GPT 4o 2026-02-10', 'GPT 4o 2026-04-15']);
});

test('selecting a tool keeps the last chat model and selecting a chat model resets the tool', () => {
  const tool = { ...remote, id: 'whisper-1', type: 'transcriber' };
  assert.deepEqual(rememberModel(tool), { tool_model: tool });
  assert.deepEqual(rememberModel(local), {
    chat_model: { id: local.id, provider: local.provider, kind: local.kind, type: local.type }, tool_model: null,
  });
});

test('the preferences API sends only the changed fields', async (t) => {
  const calls = [];
  t.mock.method(globalThis, 'fetch', async (path, options) => {
    calls.push([path, options.method, options.body]);
    return Response.json({ chat_model: remote, voice: 'cedar' });
  });
  assert.deepEqual((await api.preferences()).chat_model, remote);
  assert.equal((await api.updatePreferences({ voice: 'cedar' })).voice, 'cedar');
  assert.deepEqual(calls, [
    ['/api/preferences', 'GET', undefined],
    ['/api/preferences', 'PATCH', '{"voice":"cedar"}'],
  ]);
});
