import assert from 'node:assert/strict';
import test from 'node:test';
import { api } from '../src/api.ts';
import { architectureName, autoContext, estimateMemory } from '../src/format.ts';
import { makePlan, packageActive, presets, runtimeOptions, storedLayout } from '../src/packaging.ts';

const qwen = {
  architecture: 'qwen4_moe', routed: true, predictor: true,
  bits: [4, 8, 0], weight_bytes: { 4: 22175830528, 8: 39595037184, 0: 72685606392 },
  experts4: { 0: 25790000000, 4: 22175830528, 8: 23488909824 }, group_savings: 2013265920,
  contexts: [
    { tokens: 32768, kv_bytes: { 32: 1320000000 } },
    { tokens: 65536, kv_bytes: { 32: 2640000000 } },
  ],
};

test('mixed experts change the memory estimate and automatic context together', () => {
  const full = { bits: 8, expert_bits: 4 };
  const small = { ...full, expert_group_size: 64 };
  assert.equal(estimateMemory(qwen, full, 32768), 23488909824 + 1320000000);
  assert.equal(estimateMemory(qwen, small, 65536), 21475643904 + 2640000000);
  assert.equal(estimateMemory(qwen, { bits: 4, expert_group_size: 64 }, 32768), 20162564608 + 1320000000);
  assert.equal(estimateMemory(qwen, { bits: 4, expert_bits: 8 }, 32768), 22175830528 + 39595037184 - 23488909824 + 1320000000);
  assert.equal(autoContext(qwen, full, 25e9), 32768);
  assert.equal(autoContext(qwen, small, 25e9), 65536);
});

test('presets apply only to supported architectures and keep preview free of calibration text', () => {
  const plan = (model, preset) => makePlan(model, 'original', 'smaller', preset, 64, 'int4', 'metal');
  assert.deepEqual(plan(qwen, presets(qwen)[0].value), {
    source: 'original', name: 'smaller', bits: 8, expert_bits: 4, expert_group_size: 64, table: 'int4', profile: 'uniform',
  });
  const dense = { architecture: 'gemma4' };
  assert.equal(architectureName('gemma4'), 'Gemma 4');
  assert.deepEqual(presets(dense).map((p) => p.value), ['compact', 'int8', 'source', 'auto']);
  assert.deepEqual(plan(dense, 'compact'), { source: 'original', name: 'smaller', bits: 4, profile: 'uniform' });
  const routed = { ...dense, experts4: qwen.experts4 };
  assert.equal(presets(routed)[0].value, 'mixed');
  assert.equal(plan(routed, 'mixed').table, undefined);
  assert.equal(plan(qwen, 'source').bits, 0);
  assert.equal(plan(qwen, 'int8').expert_group_size, undefined);
  assert.equal(plan(qwen, 'balanced').profile, 'balanced');
  const auto = plan(qwen, 'auto');
  assert.equal(auto.backend, 'metal');
  assert.equal(auto.calibration, undefined);
  assert.equal(auto.expert_bits, 4);
});

test('fixed weights clear stale overrides and preserve independent KV and GPU options', () => {
  const pkg = { package: { bits: 8, expert_bits: 4, table: 'int4' }, predictor: true, routed: true };
  const old = { backend: 'metal', bits: 4, expert_bits: 8, expert_group_size: 64, kv_bits: 8, mtp: true, expert_cache_mib: 4096 };
  assert.deepEqual(runtimeOptions(pkg, old), { backend: 'metal', bits: 0, kv_bits: 8, mtp: true, expert_cache_mib: 4096 });
  assert.deepEqual(runtimeOptions({ modelopt_nvfp4: true }, old), { backend: 'metal', bits: 0, kv_bits: 8 });
  assert.deepEqual(runtimeOptions(pkg, { ...old, backend: 'cpu' }), { backend: 'cpu', bits: 0, kv_bits: 8 });
  assert.equal(old.bits, 4);
  assert.equal(storedLayout(pkg), 'INT8 · INT4 experts');
  assert.equal(storedLayout({ modelopt_nvfp4: true }), 'NVIDIA NVFP4');
  assert.equal(storedLayout({ package: { bits: 4, int8_groups: ['attention'] } }), 'INT4 + INT8');
});

test('active package phases reconnect, completed results are dismissible', () => {
  assert(!packageActive());
  for (const state of ['preparing', 'waiting', 'calibrating', 'writing', 'verifying', 'cancelling']) {
    assert(packageActive({ id: '1', state }));
  }
  for (const state of ['failed', 'complete', 'cancelled']) assert(!packageActive({ id: '1', state }));
});

test('package preview is abortable and cancellation is bound to its job ID', async (t) => {
  const { signal } = new AbortController();
  const calls = [];
  t.mock.method(globalThis, 'fetch', async (url, opts) => {
    calls.push([url, opts.method, opts.signal, opts.body]);
    return Response.json({});
  });
  const req = { source: 'original', name: 'mixed', profile: 'uniform', bits: 8 };
  await api.previewPackage(req, signal);
  await api.startPackage(req);
  await api.packageStatus();
  await api.cancelPackage('abc/def');
  assert.deepEqual(calls, [
    ['/api/local/package/preview', 'POST', signal, JSON.stringify(req)],
    ['/api/local/package', 'POST', undefined, JSON.stringify(req)],
    ['/api/local/package', 'GET', undefined, undefined],
    ['/api/local/package/abc%2Fdef', 'DELETE', undefined, undefined],
  ]);
});

test('an encoder or missing assistant cannot inherit stale speculation and decoder options', () => {
  const old = { backend: 'metal', bits: 4, kv_bits: 8, context: 8192, assistant: '/draft', mtp: true, expert_cache_mib: 4096 };
  const base = { path: '/a', model: 'a', idle_timeout: 120 };
  assert.deepEqual(runtimeOptions({ embeddings: true, architecture: 'mistral_contrastive' }, { ...old, ...base }),
    { ...base, backend: 'metal', bits: 0, architecture: 'mistral_contrastive' });
  assert.equal(runtimeOptions({}, old).assistant, undefined);
  assert.equal(runtimeOptions({ assistant: '/draft' }, old).assistant, '/draft');
  assert.equal(runtimeOptions({ assistant: '/draft' }, { ...old, backend: 'cpu' }).assistant, undefined);
});
