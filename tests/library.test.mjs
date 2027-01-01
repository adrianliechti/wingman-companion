import assert from 'node:assert/strict';
import test from 'node:test';
import { cached, families, groups, remaining, versionFor } from '../src/library.ts';

const int4 = 'Muse-Glimmer-1.5-30B-INT4';
const fp4 = 'Muse-Glimmer-1.5-30B-NVFP4';
const vox = 'Voxtral-Mini-4B-Realtime-2602';
const model = (id, state = 'available', extra) => ({
  id, state, size: 100, bytes: state === 'installed' ? 100 : 0,
  task: id.endsWith('-assistant') ? 'assistant' : 'generate', ...extra,
});
const folder = (name, extra) => ({
  name, path: '/models/' + name, served: true, supported: true, defaults: { model: name.toLowerCase() }, ...extra,
});
const sections = (list, section) => groups(list, section).flatMap((g) => g.items.map((f) => f.name));

test('a family appears once and each precision keeps its own assistant and API settings', () => {
  const local = { type: 'local', id: 'override', local: { model: 'custom', backend: 'metal', assistant: '/a' } };
  const list = families([
    model(int4), model(fp4, 'installed'), model(int4 + '-assistant', 'blocked'), model(fp4 + '-assistant', 'installed'),
  ], { models: [folder(fp4, { provider: local.id, assistant: '/a' })] }, [local]);
  assert.deepEqual(sections(list, 'Installed'), ['Muse Glimmer 1.5']);
  assert.deepEqual(sections(list, 'Discover'), []);
  assert.equal(list[0].versions.length, 2);
  const selected = versionFor(list[0]);
  assert.equal(selected.id, fp4);
  assert.equal(selected.helper.id, fp4 + '-assistant');
  assert.equal(selected.options.model, 'custom');
  assert.equal(selected.options.assistant, '/a');
  assert.equal(versionFor(list[0], int4).helper.state, 'blocked');
});

test('Discover offers Gemma chat variants while base model folders stay accessible', () => {
  const base = 'gemma-4-26B-A4B';
  const downloads = [model(base), model(base + '-it'), model('gemma-4-31B')];
  assert.deepEqual(sections(families(downloads, undefined, []), 'Discover'), ['Gemma 4']);
  const list = families(downloads, { models: [folder(base)] }, []);
  assert.deepEqual(sections(list, 'Installed'), [base.toLowerCase()]);
  const [paused] = families([model(base, 'paused')], undefined, []);
  assert.equal(versionFor(paused).id, base);
});

test('the cache and transfer groups select the relevant variant and preserve partial downloads', () => {
  const list = families([
    model(int4), model(fp4, 'paused', { bytes: 40, cached_bytes: 60 }), model(vox, 'available', { task: 'transcribe' }),
  ], undefined, []);
  const [ready, more] = groups(list, 'Discover');
  assert.equal(ready.title, 'Ready from cache');
  const hit = versionFor(ready.items[0]);
  assert.equal(hit.id, fp4);
  assert.equal(cached(hit.download), true);
  assert.equal(remaining(hit.download), 0);
  assert.equal(remaining(model(vox, 'paused', { bytes: 40, cached_bytes: 5 })), 55);
  assert.equal(more.items[0].name, 'Voxtral Realtime');
  const [active] = families([model(int4, 'installed'), model(fp4, 'downloading')], undefined, []);
  assert.equal(versionFor(active).id, fp4);
  assert.equal(versionFor(active, int4).id, int4);
});

test('orphan helpers stay manageable under their base and never appear as a standalone model', () => {
  const list = families([model(int4), model(int4 + '-assistant', 'installed')], undefined, []);
  assert.equal(list.length, 1);
  assert.deepEqual(sections(list, 'Discover'), ['Muse Glimmer 1.5']);
  assert.equal(versionFor(list[0]).helper.state, 'installed');
});

test('custom folders, symlinks and external settings survive missing catalog or discovery responses', () => {
  const folders = { models: [folder('a', { architecture: 'muse_glimmer' }), folder('b', { architecture: 'muse_glimmer' }),
    folder('voice', { speech_generation: true })], external: ['elsewhere'] };
  const providers = [{ id: 'elsewhere', type: 'local', local: { model: 'C' } }];
  const list = families([], folders, providers);
  assert.deepEqual(sections(list, 'Installed'), ['a', 'b', 'C', 'voice']);
  assert.equal(list.find((f) => f.name === 'voice').task, 'speech');
  assert.equal(list.find((f) => f.name === 'C').versions[0].provider.id, 'elsewhere');
  const links = families([model(vox, 'external', { task: 'transcribe' })], undefined, []);
  assert.deepEqual(sections(links, 'Installed'), ['Voxtral Realtime']);
  assert.deepEqual(sections(links, 'Discover'), []);
});
