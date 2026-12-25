import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { AudioRecorder } from '@tanstack/ai-client';
import { Check, FileAudio, Mic, X } from 'lucide-react';
import { api, type GatewayModel } from '../api';
import { isAudioFile, recordingWav } from '../audio';
import { formatCountdown } from '../format';
import { modelName } from '../models';
import { useNow } from '../live';
import { ErrorText, IconButton, Spinner } from './ui';

type Input =
  | { phase: 'opening' | 'stopping' | 'transcribing' }
  | { phase: 'recording'; started: number }
  | { phase: 'ready'; audio: Blob; name: string };

function microphoneError(error: Error) {
  if (error.name === 'NotAllowedError') return 'Allow Wingman to use the microphone in your privacy settings, or choose an audio file.';
  if (error.name === 'NotFoundError') return 'No microphone found. Connect one or choose an audio file.';
  return error.message;
}

/** Each capture or upload belongs to the model selected when it started.
 * A late permission grant or response must never reach a different draft. */
export function useTranscription(model: GatewayModel | undefined, onText: (text: string) => void) {
  const [input, setInput] = useState<Input>();
  const [error, setError] = useState<string>();
  const current = useRef<AbortController | null>(null);
  const mic = useRef<AudioRecorder | null>(null);

  const cancel = useCallback(() => {
    current.current?.abort();
    current.current = null;
    mic.current?.cancel();
    mic.current = null;
    setInput(undefined);
    setError(undefined);
  }, []);

  useLayoutEffect(() => cancel, [model?.id, model?.kind, model?.provider, cancel]);
  useEffect(() => {
    if (!input) return;
    const escape = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !document.querySelector('dialog[open]')) cancel();
    };
    window.addEventListener('keydown', escape);
    window.addEventListener('pagehide', cancel);
    return () => {
      window.removeEventListener('keydown', escape);
      window.removeEventListener('pagehide', cancel);
    };
  }, [input, cancel]);

  const record = async () => {
    if (!model || current.current) return;
    if (!AudioRecorder.isSupported()) {
      setError('Microphone recording is unavailable. Choose an audio file instead.');
      return;
    }
    setError(undefined);
    const job = new AbortController();
    current.current = job;
    const failed = (err: Error) => {
      if (job.signal.aborted) return;
      cancel();
      setError(microphoneError(err));
    };
    const recorder = new AudioRecorder({ audio: { channelCount: 1 }, onError: failed });
    mic.current = recorder;
    setInput({ phase: 'opening' });
    try {
      await recorder.start();
      if (job.signal.aborted) return;
      setInput({ phase: 'recording', started: Date.now() });
    } catch (e) {
      failed(e as Error);
    }
  };

  const choose = (files: FileList) => {
    if (!model || current.current || !files.length) return;
    if (files.length !== 1 || !isAudioFile(files[0])) {
      setError('Choose one audio file to transcribe.');
      return;
    }
    setError(undefined);
    current.current = new AbortController();
    setInput({ phase: 'ready', audio: files[0], name: files[0].name });
  };

  // Stop a forgotten microphone before reaching the gateway upload limit.
  // Keep the recording for review without sending it automatically.
  useEffect(() => {
    if (input?.phase !== 'recording') return;
    const recorder = mic.current!;
    const job = current.current!;
    // Removing a device can end the stream without a MediaRecorder error.
    // A user-initiated stop always goes through 'stopping' first.
    const unsubscribe = recorder.subscribe((state) => {
      if (state === 'stopping') unsubscribe();
      if (state === 'idle' && !job.signal.aborted) {
        cancel();
        setError('The microphone stopped unexpectedly. Reconnect it or choose an audio file.');
      }
    });
    const timeout = window.setTimeout(async () => {
      if (job.signal.aborted || recorder.state !== 'recording') return;
      setInput({ phase: 'stopping' });
      try {
        const recording = await recorder.stop();
        if (!job.signal.aborted) setInput({ phase: 'ready', audio: recording.blob, name: '10-minute recording' });
      } catch (e) {
        if (!job.signal.aborted) {
          cancel();
          setError((e as Error).message);
        }
      }
    }, 10 * 60_000);
    return () => {
      unsubscribe();
      clearTimeout(timeout);
    };
  }, [input, cancel]);

  const transcribe = async () => {
    const job = current.current;
    if (!model || !job || (input?.phase !== 'recording' && input?.phase !== 'ready')) return;
    setInput({ phase: 'transcribing' });
    setError(undefined);
    let recording = input.phase === 'ready' ? input : undefined;
    try {
      if (!recording) {
        const { blob } = await mic.current!.stop();
        recording = { phase: 'ready', audio: blob, name: 'Recording' };
      }
      const wav = await recordingWav(recording.audio, job.signal);
      const text = await api.transcribe(model.id, wav, job.signal);
      if (job.signal.aborted) return;
      cancel();
      onText(text);
    } catch (e) {
      if (job.signal.aborted) return;
      if (recording) setInput(recording);
      else cancel();
      setError((e as Error).message);
    }
  };

  return { input, model, error, record, choose, transcribe, cancel };
}

function RecordingTime({ started }: { started: number }) {
  const now = useNow();
  return <span className="tabular">Recording {formatCountdown(Math.floor((now - started) / 1000) * 1000)}</span>;
}

export function TranscriptionStatus({ job }: { job: ReturnType<typeof useTranscription> }) {
  const { model, input, error } = job;
  if (!model) return null;
  const recording = input?.phase === 'recording';
  return (
    <>
      <ErrorText>{error}</ErrorText>
      {input && (
        <div className="card flex items-center gap-2 px-2.5 py-2">
          <div className="flex min-w-0 flex-1 items-center gap-2" role="status">
            {recording ? <Mic className="size-4 animate-pulse text-danger" /> :
              input.phase === 'ready' ? <FileAudio className="size-4 shrink-0 text-fg-muted" /> : <Spinner />}
            <div className="flex min-w-0 flex-col gap-0.5">
              {recording ? <RecordingTime started={input.started} /> :
                input.phase === 'ready' ? <span className="truncate">{input.name}</span> :
                input.phase === 'opening' ? 'Preparing microphone…' :
                input.phase === 'stopping' ? 'Finishing recording…' : 'Transcribing…'}
              <span className="hint truncate">
                {model.kind === 'remote' ? `Audio goes to ${model.provider}` : 'On this device'} · {modelName(model.id)}
              </span>
            </div>
          </div>
          {(recording || input.phase === 'ready') && (
            <button type="button" className="btn btn-primary" onClick={job.transcribe}>
              <Check />{recording ? 'Stop and transcribe' : 'Transcribe'}
            </button>
          )}
          <IconButton label={recording ? 'Discard recording' : 'Cancel transcription'} onClick={job.cancel}><X /></IconButton>
        </div>
      )}
    </>
  );
}
