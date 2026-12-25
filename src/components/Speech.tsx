import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { Download, Square, Volume2, X } from 'lucide-react';
import { api, type GatewayModel } from '../api';
import { modelChoice, modelName, modelOptions } from '../models';
import type { UserPreferences } from '../preferences';
import { sameModel } from '../quickEntry';
import { Dialog, ErrorText, Field, IconButton, Select, Spinner } from './ui';

// The gateway maps these voice names to the corresponding Gemini voices.
const voices = ['alloy', 'ash', 'ballad', 'coral', 'echo', 'fable', 'nova', 'onyx', 'sage', 'shimmer', 'verse', 'marin', 'cedar'];

export function useSpeechModels(models: GatewayModel[], { values, save }: UserPreferences) {
  const transcribers = models.filter((m) => m.type === 'transcriber');
  const synthesizers = models.filter((m) => m.type === 'synthesizer');
  const preferred = (choices: GatewayModel[], picked?: GatewayModel | null) =>
    choices.find((m) => picked && sameModel(picked, m)) ?? choices.find((m) => m.kind === 'local') ?? choices[0];
  const select = (key: 'transcriber' | 'synthesizer', id: string) => {
    const model = models.find((m) => m.id === id && m.type === key);
    if (model) save({ [key]: modelChoice(model) });
  };
  return {
    transcribers, synthesizers,
    transcriber: preferred(transcribers, values.transcriber),
    synthesizer: preferred(synthesizers, values.synthesizer),
    voice: values.voice && voices.includes(values.voice) ? values.voice : 'alloy',
    setInput: (id: string) => select('transcriber', id),
    setOutput: (id: string) => select('synthesizer', id),
    setVoice: (voice: string) => save({ voice }),
  };
}

export type SpeechModels = ReturnType<typeof useSpeechModels>;

export function VoiceSelect({ speech }: { speech: SpeechModels }) {
  return (
    <Select
      label="Voice"
      value={speech.voice}
      onChange={speech.setVoice}
      options={voices.map((value) => ({ value, label: value[0].toUpperCase() + value.slice(1) }))}
    />
  );
}

export function SpeechSettings({ speech, onClose }: { speech: SpeechModels; onClose: () => void }) {
  const { transcriber, synthesizer } = speech;
  return (
    <Dialog title="Speech in Chat" width="max-w-sm" onClose={onClose}>
      <div className="flex flex-col gap-4">
        {transcriber && (
          <Field
            label="Speech to text"
            hint={transcriber.kind === 'local' ? 'Recordings are transcribed on this device.' :
              `Transcribing sends your recording to ${transcriber.provider}.`}
          >
            <Select label="Speech to text" value={transcriber.id} options={modelOptions(speech.transcribers)} onChange={speech.setInput} />
          </Field>
        )}
        {synthesizer && (
          <Field
            label="Read aloud"
            hint={synthesizer.kind === 'local' ? 'Speech is generated on this device.' :
              `Reading aloud sends the selected reply to ${synthesizer.provider}.`}
          >
            <Select label="Read aloud" value={synthesizer.id} options={modelOptions(speech.synthesizers)} onChange={speech.setOutput} />
          </Field>
        )}
        {synthesizer?.kind === 'remote' && <Field label="Voice"><VoiceSelect speech={speech} /></Field>}
      </div>
    </Dialog>
  );
}

interface Output {
  id: string;
  audio?: Blob;
  error?: string;
}

/** One player per window. Starting another request stops the previous one. */
export function useSpeechOutput(model: GatewayModel | undefined, voice: string) {
  const [output, setOutput] = useState<Output>();
  const pending = useRef<AbortController | null>(null);
  const stop = useCallback(() => {
    pending.current?.abort();
    pending.current = null;
    setOutput(undefined);
  }, []);
  useLayoutEffect(() => stop, [model?.id, model?.kind, model?.provider, voice, stop]);

  const speak = async (id: string, text: string) => {
    if (!model) return;
    stop();
    const job = new AbortController();
    pending.current = job;
    setOutput({ id });
    try {
      const audio = await api.synthesize(model.id, text, model.kind === 'remote' ? voice : undefined, job.signal);
      if (!job.signal.aborted) setOutput({ id, audio });
    } catch (e) {
      if (!job.signal.aborted) setOutput({ id, error: (e as Error).message });
    } finally {
      if (pending.current === job) pending.current = null;
    }
  };

  return { model, speak, stop, output };
}

export type SpeechOutput = ReturnType<typeof useSpeechOutput>;

function Player({ audio, onClose }: { audio: Blob; onClose: () => void }) {
  const [url, setURL] = useState<string>();
  const player = useRef<HTMLAudioElement>(null);
  useEffect(() => {
    const element = player.current;
    const src = URL.createObjectURL(audio);
    setURL(src);
    return () => {
      element?.pause();
      URL.revokeObjectURL(src);
    };
  }, [audio]);

  return (
    <div className="flex w-full max-w-md items-center gap-1">
      <audio ref={player} aria-label="Generated speech" className="h-9 min-w-0 flex-1" src={url} controls autoPlay />
      <a className="btn btn-ghost btn-icon" title="Save WAV" aria-label="Save WAV" href={url} download="wingman-speech.wav">
        <Download />
      </a>
      <IconButton label="Stop playback" onClick={onClose}><X /></IconButton>
    </div>
  );
}

export function SpeechResult({ speech }: { speech: SpeechOutput }) {
  const { output, stop } = speech;
  if (!output) return null;
  if (output.error) return <ErrorText>{output.error}</ErrorText>;
  if (output.audio) return <Player audio={output.audio} onClose={stop} />;
  return (
    <div className="flex items-center gap-2 text-xs text-fg-dim" role="status">
      <Spinner /> Generating speech…
      <IconButton label="Stop generating speech" onClick={stop}><Square className="fill-current" /></IconButton>
    </div>
  );
}

export function ReadAloud({ speech, id, text }: { speech: SpeechOutput; id: string; text: string }) {
  const { model, output } = speech;
  if (!model || !text) return null;
  const active = output?.id === id;
  return (
    <div className="flex flex-col items-start gap-1">
      {(!active || output.error) && (
        <button
          type="button"
          className="btn btn-ghost -ml-1.5 h-6 max-w-full px-1.5 text-xs text-fg-dim"
          title={`Read aloud with ${modelName(model.id)} · ${model.provider}`}
          onClick={() => speech.speak(id, text)}
        >
          <Volume2 /><span className="truncate">Read aloud{model.kind === 'remote' && ` · ${model.provider}`}</span>
        </button>
      )}
      {active && <SpeechResult speech={speech} />}
    </div>
  );
}
