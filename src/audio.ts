// Send only the samples to the speech model. MediaRecorder uses different
// containers on WebKit and Chromium, while both providers accept PCM WAV.
const rate = 16000;
const maxBytes = 25 * 1024 * 1024 - 4096; // leave room for the multipart fields

export function isAudioFile(file: File) {
  return file.type.startsWith('audio/') || /\.(wav|mp3|m4a|aac|flac|oga|ogg|opus|webm)$/i.test(file.name);
}

export async function recordingWav(blob: Blob, signal: AbortSignal) {
  if (!blob.size) throw new Error('The recording is empty.');
  if (blob.size > maxBytes) throw new Error('Choose an audio file smaller than 25 MB.');
  const data = await blob.arrayBuffer();
  signal.throwIfAborted();
  // decodeAudioData resamples to the context's rate without playing the file.
  const context = new OfflineAudioContext(1, 1, rate);
  const audio = await context.decodeAudioData(data).catch(() => {
    throw new Error('Could not decode the recording. Try a WAV file.');
  });
  signal.throwIfAborted();
  return encodeWav(audio);
}

export function encodeWav(audio: Pick<AudioBuffer, 'numberOfChannels' | 'getChannelData' | 'length'>) {
  const size = audio.length * 2;
  if (!size || !audio.numberOfChannels) throw new Error('The recording is empty.');
  if (size + 44 > maxBytes) throw new Error('The decoded recording exceeds 25 MB. Choose a shorter clip.');
  const view = new DataView(new ArrayBuffer(44 + size));
  const write = (offset: number, text: string) => {
    for (let i = 0; i < text.length; i++) view.setUint8(offset + i, text.charCodeAt(i));
  };
  write(0, 'RIFF');
  view.setUint32(4, 36 + size, true);
  write(8, 'WAVEfmt ');
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, 1, true);
  view.setUint32(24, rate, true);
  view.setUint32(28, rate * 2, true);
  view.setUint16(32, 2, true);
  view.setUint16(34, 16, true);
  write(36, 'data');
  view.setUint32(40, size, true);
  const channels = Array.from({ length: audio.numberOfChannels }, (_, i) => audio.getChannelData(i));
  for (let i = 0; i < audio.length; i++) {
    let sample = 0;
    for (const channel of channels) sample += channel[i];
    sample = Math.round(sample * 32768 / channels.length);
    view.setInt16(44 + i * 2, Math.max(-32768, Math.min(32767, sample)), true);
  }
  return new Blob([view.buffer], { type: 'audio/wav' });
}
