import assert from 'node:assert/strict';
import test from 'node:test';
import { api } from '../src/api.ts';
import { encodeWav, isAudioFile, recordingWav } from '../src/audio.ts';

function audio(...channels) {
  return { length: channels[0].length, numberOfChannels: channels.length, getChannelData: (i) => channels[i] };
}

test('recordings mix channels into a complete mono 16 kHz PCM WAV, clipping at signed 16-bit limits', async () => {
  const wav = encodeWav(audio([-2, 1, 0.5, 0], [-2, -1, 0, 3]));
  assert.equal(wav.type, 'audio/wav');
  const bytes = Buffer.from(await wav.arrayBuffer());
  assert.equal(bytes.toString('ascii', 0, 4), 'RIFF');
  assert.equal(bytes.readUInt32LE(4), bytes.length - 8);
  assert.equal(bytes.toString('ascii', 8, 16), 'WAVEfmt ');
  assert.equal(bytes.readUInt32LE(16), 16);
  assert.equal(bytes.readUInt16LE(20), 1);
  assert.equal(bytes.readUInt16LE(22), 1);
  assert.equal(bytes.readUInt32LE(24), 16000);
  assert.equal(bytes.readUInt32LE(28), 32000);
  assert.equal(bytes.readUInt16LE(32), 2);
  assert.equal(bytes.readUInt16LE(34), 16);
  assert.equal(bytes.toString('ascii', 36, 40), 'data');
  assert.equal(bytes.readUInt32LE(40), 8);
  assert.deepEqual([44, 46, 48, 50].map((offset) => bytes.readInt16LE(offset)), [-32768, 0, 8192, 32767]);
});

test('audio input rejects empty or oversized clips and respects cancellation before decoding', async () => {
  assert.equal(isAudioFile(new File([], 'memo.M4A')), true);
  assert.equal(isAudioFile(new File([], 'memo', { type: 'audio/webm' })), true);
  assert.equal(isAudioFile(new File([], 'photo.jpg', { type: 'image/jpeg' })), false);
  assert.throws(() => encodeWav(audio([])), /empty/);
  assert.throws(() => encodeWav({ numberOfChannels: 1, length: 13_107_200 }), /25 MB/);
  const { signal } = new AbortController();
  await assert.rejects(recordingWav(new Blob(), signal), /empty/);
  await assert.rejects(recordingWav({ size: 25 * 1024 * 1024 }, signal), /25 MB/);
  await assert.rejects(recordingWav(new Blob(['a']), AbortSignal.abort()), { name: 'AbortError' });
});

test('transcription sends just the selected model and a WAV with a neutral filename', async (t) => {
  const { signal } = new AbortController();
  const wav = encodeWav(audio([0.5, 0]));
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    assert.equal(url, '/api/gateway/v1/audio/transcriptions');
    assert.equal(init.method, 'POST');
    assert.equal(init.signal, signal);
    assert.ok(init.body instanceof FormData);
    assert.deepEqual([...init.body.keys()], ['model', 'file']);
    assert.equal(init.body.get('model'), 'listener');
    const file = init.body.get('file');
    assert.equal(file.name, 'recording.wav');
    assert.equal(file.type, 'audio/wav');
    assert.deepEqual(await file.arrayBuffer(), await wav.arrayBuffer());
    return Response.json({ text: '  Hello!\n' });
  });
  assert.equal(await api.transcribe('listener', wav, signal), 'Hello!');
});

test('speech uses WAV, forwards the abort signal, and only sends a voice when selected', async (t) => {
  const { signal } = new AbortController();
  const requests = [];
  const wav = encodeWav(audio([0.2, 0]));
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    assert.equal(url, '/api/gateway/v1/audio/speech');
    assert.equal(init.method, 'POST');
    assert.equal(init.signal, signal);
    assert.equal(init.headers['Content-Type'], 'application/json');
    requests.push(JSON.parse(init.body));
    return new Response(wav, { headers: { 'Content-Type': 'application/octet-stream' } });
  });
  const result = await api.synthesize('local', 'Hello', undefined, signal);
  assert.equal(result.type, 'audio/wav');
  assert.deepEqual(await result.arrayBuffer(), await wav.arrayBuffer());
  await api.synthesize('remote', 'Bonjour', 'nova', signal);
  assert.deepEqual(requests, [
    { model: 'local', input: 'Hello', response_format: 'wav' },
    { model: 'remote', input: 'Bonjour', response_format: 'wav', voice: 'nova' },
  ]);
});

test('speech reports gateway errors, empty transcripts and invalid audio', async (t) => {
  const { signal } = new AbortController();
  const replies = [
    Response.json({ error: { message: 'Model unavailable' } }, { status: 404 }),
    Response.json({ text: '  ' }),
    new Response('invalid audio'.repeat(5)),
  ];
  t.mock.method(globalThis, 'fetch', async () => replies.shift());
  await assert.rejects(api.synthesize('model', 'Hi', undefined, signal), /Model unavailable/);
  await assert.rejects(api.transcribe('model', new Blob(), signal), /No speech/);
  await assert.rejects(api.synthesize('model', 'Hi', undefined, signal), /playable WAV/);
});
