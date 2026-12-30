import assert from 'node:assert/strict';
import test from 'node:test';
import { estimateMemory, effectiveContext } from '../src/format.ts';
import { computer, copySettings, matches, precision, suggest, summary } from '../src/recommend.ts';

const GiB = 1024 ** 3;
function mac(ram = 32, percent = 75) {
  return {
    backend: 'metal', memory: { total: ram * GiB, budget: ram * GiB * percent / 100 },
    gpu: { backend: 'metal', name: 'Apple M4', memory: ram * GiB * 0.78 },
  };
}
const initial = { model: 'mine', backend: 'metal', bits: 4, kv_bits: 32, context: 0, idle_timeout: 900 };
const qwen = {
  supported: true, architecture: 'qwen4_moe', routed: true, can_pack: true,
  bits: [4, 8, 0], weight_bytes: { 0: 72685606392, 4: 22175830528, 8: 39595037184 },
  experts4: { 0: 25786798592, 4: 22175830528, 8: 23488909824 }, group_savings: 2013265920,
  contexts: [8192, 16384, 32768, 65536, 131072, 262144].map((tokens) => ({
    tokens, kv_bytes: { 32: tokens * 42240, 8: tokens * 12800, 4: tokens * 7680 },
  })),
};

test('the same inspected model adapts to the user budget and hardware without changing saved options', () => {
  const base = Object.freeze({ ...initial });
  const s = suggest(qwen, base, mac());
  assert.equal(s.fit, 'comfortable');
  assert.deepEqual(copySettings(s), { preset: 'mixed', group: 64 });
  assert.equal(s.tokens, 32768);
  assert.equal(s.bytes, 22859764224);
  assert.equal(s.tuning.context, 32768); // Automatic would use 64K without the buffer reserve.
  assert.equal(matches(s, base), false);
  assert.equal(matches(s, { ...base, ...s.tuning }), true);
  assert.equal(suggest(qwen, base, mac(64)).tuning.bits, 8);
  assert.deepEqual(copySettings(suggest(qwen, base, mac(64))), { preset: 'int8', group: 32 });
  assert.deepEqual(copySettings(suggest(qwen, base, mac(36))), { preset: 'mixed', group: 32 });
  assert.equal(suggest(qwen, base, mac(32, 50)).fit, 'over');
  assert.equal(suggest(qwen, base, mac(16)).fit, 'over');
  assert.equal(suggest(qwen, base, mac(28)).tuning.bits, 4);
  assert.equal(suggest(qwen, base, mac(28)).tuning.expert_group_size, 64);
  assert.equal(suggest(qwen, base, mac(28)).tuning.kv_bits, 8);
});

test('respects manual context and preserves unrelated settings including explicit offload and draft choices', () => {
  const next = { ...initial, context: 131072, mtp: true, expert_cache_mib: 8192 };
  const s = suggest(qwen, next, mac());
  assert.equal(s.tuning.context, 131072);
  assert.equal(s.tuning.kv_bits, 8);
  assert.equal(s.tuning.expert_cache_mib, 8192);
  const applied = { ...next, ...s.tuning };
  for (const field of ['model', 'idle_timeout', 'backend', 'mtp', 'expert_cache_mib']) assert.equal(applied[field], next[field]);
  assert.equal(matches(suggest(qwen, applied, mac()), applied), true);
});

test('uses the smaller of measured device capacity and model budget, with no inference from host RAM for unmeasured GPUs', () => {
  const system = { ...mac(128), backend: 'cpu', gpu: { backend: 'cuda', memory: 16 * GiB, name: 'Test GPU' } };
  assert.equal(computer(system, 'cuda').limit, 16 * GiB);
  assert.equal(computer(system, 'cpu').limit, 96 * GiB);
  assert.equal(computer(mac(32, 90), 'metal').limit, mac().gpu.memory);
  assert.equal(suggest(qwen, { ...initial, backend: 'cuda' }, system).fit, 'over');
  assert.equal(suggest(qwen, { ...initial, backend: 'cpu' }, system).fit, 'comfortable');
  assert.equal(suggest(qwen, initial, system), undefined);
  assert.equal(suggest(qwen, initial, { ...mac(), gpu: null }), undefined);
  assert.equal(suggest(qwen, initial, mac(0)), undefined);
  assert.equal(suggest({ ...qwen, supported: false }, initial, mac()), undefined);
  assert.equal(suggest({ ...qwen, weight_bytes: {} }, initial, mac()), undefined);
  assert.equal(suggest({ ...qwen, contexts: [] }, initial, mac()), undefined);
});

test('fixed layouts retain their decoder and avoid counting expert staging as a RAM discount', () => {
  const fixed = {
    ...qwen, can_pack: false, bits: [0], weight_bytes: { 0: 23.77e9 }, modelopt_nvfp4: true,
    experts4: undefined, group_savings: undefined,
  };
  const nv = suggest(fixed, initial, mac());
  assert.equal(nv.fit, 'tight');
  assert.equal(nv.tuning.bits, 0);
  assert.equal(nv.tuning.expert_bits, undefined);
  assert.equal(nv.tuning.expert_group_size, undefined);
  assert.equal(nv.tuning.expert_cache_mib, 4096);
  assert(nv.bytes > fixed.weight_bytes[0]);
  assert.match(summary(fixed, nv), /NVIDIA NVFP4.*4 GiB expert cache/);
  assert.equal(suggest(fixed, { ...initial, backend: 'cpu' }, mac()).tuning.expert_cache_mib, undefined);
  assert.equal(suggest(fixed, initial, mac(64)).tuning.expert_cache_mib, undefined);

  const dense = { ...fixed, architecture: 'gemma4', weight_bytes: { 0: 31.48e9 }, routed: false };
  assert.equal(suggest(dense, initial, mac()).fit, 'over');
  const pkg = { ...fixed, modelopt_nvfp4: false, package: { bits: 8, expert_bits: 4 }, weight_bytes: { 0: 21475643904 } };
  const s = suggest(pkg, initial, mac());
  assert.equal(s.tuning.bits, 0);
  assert.equal(s.tuning.expert_bits, undefined);
  assert.equal(s.tuning.expert_cache_mib, undefined);
  assert.match(summary(pkg, s), /INT8 · INT4 experts/);
});

test('uses only supported layouts for dense, prequantized, image, and speech models', () => {
  const dense = { ...qwen, architecture: 'gemma4', experts4: undefined, group_savings: undefined, routed: false,
    weight_bytes: { 0: 62.55e9, 4: 19.19e9, 8: 34.54e9 } };
  for (const [system, bits] of [[mac(), 4], [mac(64), 8]]) {
    const s = suggest(dense, initial, system);
    assert.equal(s.tuning.bits, bits);
    assert.equal(s.tuning.expert_bits, undefined);
    assert.equal(s.tuning.expert_group_size, undefined);
  }
  const muse = { ...dense, architecture: 'muse_glimmer', bits: [4], assistant_bytes: 1750416504, weight_bytes: { 4: 14367468544 } };
  const s = suggest(muse, { ...initial, assistant: '/assistant' }, mac());
  assert.equal(precision(muse, s.tuning), 'As shipped');
  assert.equal(s.bytes, estimateMemory(muse, { ...initial, ...s.tuning, assistant: '/assistant' }, s.tokens));
  const image = { supported: true, bits: [0, 8, 4], contexts: [], image_generation: true,
    weight_bytes: { 0: 32.44e9, 8: 26.21e9, 4: 22.66e9 } };
  assert.equal(suggest(image, initial, mac()).tuning.bits, 4);
  assert.equal(suggest(image, initial, mac(36)).tuning.bits, 8);
  assert.equal(suggest(image, initial, mac(64)).tuning.bits, 0);
  const cpu = suggest(image, { ...initial, backend: 'cpu' }, mac());
  assert.equal(cpu.tuning.bits, 0);
  assert.equal(cpu.fit, 'over');
  const speech = { ...image, image_generation: false, transcription: true, bits: [0], weight_bytes: { 0: 1.6e9 } };
  assert.equal(suggest(speech, initial, mac()).tuning.bits, 0);
});

test('each applied configuration agrees with the loader estimate and remains selected', () => {
  for (const size of [16, 25, 27, 28, 30, 32, 36, 48, 64, 96, 128]) {
    for (const context of [0, 8192, 32768, 65536, 131072, 262144]) {
      const info = mac(size);
      const options = { ...initial, context };
      const s = suggest(qwen, options, info);
      if (s.fit === 'over') {
        assert(s.bytes > info.memory.budget);
        continue;
      }
      const applied = { ...options, ...s.tuning };
      const tokens = effectiveContext(qwen, applied, info.memory.budget);
      assert.equal(tokens, s.tokens);
      assert.equal(estimateMemory(qwen, applied, tokens), s.bytes);
      assert(s.bytes <= info.memory.budget);
      assert(matches(suggest(qwen, applied, info), applied), `${size} GiB at ${context} tokens`);
    }
  }
});

test('Muse and Mistral suggestions follow device defaults without limiting an explicit longer window', () => {
  const muse = { ...qwen, architecture: 'muse_glimmer', bits: [4], experts4: undefined, group_savings: undefined };
  assert.equal(suggest(muse, initial, mac(128)).tokens, 131072);
  assert.equal(suggest(muse, { ...initial, context: 262144 }, mac(128)).tokens, 262144);
  const mistral = { ...muse, architecture: 'mistral5_nano', bits: [4, 8], weight_bytes: { 4: 55 * GiB, 8: 50 * GiB } };
  assert.equal(suggest(mistral, initial, mac(128)).tuning.bits, 4);
  const cuda = { ...mac(128), gpu: { backend: 'cuda', memory: 80 * GiB } };
  assert.equal(suggest(mistral, { ...initial, backend: 'cuda' }, cuda).tuning.bits, 8);
  for (const task of ['embeddings', 'reranking', 'speech_generation', 'transcription']) {
    const engine = { [task]: true, supported: true, bits: [0], contexts: [], weight_bytes: { 0: 4e9 } };
    assert.equal(suggest(engine, initial, mac()).tokens, 0);
    assert.equal(estimateMemory(engine, initial, 0), 4e9);
  }
});
