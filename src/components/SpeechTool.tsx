import { useRef } from 'react';
import { AudioLines, Download, FileAudio, Mic, Volume2 } from 'lucide-react';
import type { GatewayModel } from '../api';
import { SpeechResult, useSpeechOutput, VoiceSelect, type SpeechModels } from './Speech';
import { TranscriptionStatus, useTranscription } from './Transcription';

/** A separate scratchpad for speech models. Text stays here when switching
 * between transcription and synthesis and never enters chat history. */
export function SpeechTool({ model, preferences, text, setText }: {
  model: GatewayModel;
  preferences: SpeechModels;
  text: string;
  setText: (text: string) => void;
}) {
  const transcribing = model.type === 'transcriber';
  const file = useRef<HTMLInputElement>(null);
  const editor = useRef<HTMLTextAreaElement>(null);
  const speech = useSpeechOutput(transcribing ? undefined : model, preferences.voice(model));
  const generating = speech.output && !speech.output.audio && !speech.output.error;
  const job = useTranscription(transcribing ? model : undefined, (transcript) => {
    setText(text ? text.trimEnd() + '\n' + transcript : transcript);
    editor.current?.focus();
  });

  return (
    <div
      className="mx-auto flex min-h-0 w-full max-w-2xl flex-1 flex-col gap-3 overflow-y-auto px-5 pt-3 pb-5"
      onDragOver={(e) => { if (e.dataTransfer.types.includes('Files')) e.preventDefault(); }}
      onDrop={(e) => {
        if (!e.dataTransfer.files.length) return;
        e.preventDefault();
        if (transcribing) job.choose(e.dataTransfer.files);
      }}
    >
      <div className="flex items-center gap-2.5">
        <span className="grid size-9 shrink-0 place-items-center rounded-xl bg-bg-elevated">
          {transcribing ? <Mic className="size-4" /> : <AudioLines className="size-4" />}
        </span>
        <div className="flex min-w-0 flex-1 flex-col">
          <span className="truncate font-medium">{transcribing ? 'Speech to text' : 'Text to speech'}</span>
          <span className="hint">
            {model.kind === 'remote'
              ? `${transcribing ? 'Audio' : 'Text'} goes to ${model.provider} when you ${transcribing ? 'transcribe' : 'generate speech'}.`
              : transcribing ? 'Record or drop an audio file. The language is detected on this device.'
              : 'Enter text to generate speech on this device.'}
          </span>
        </div>
      </div>
      {transcribing && (
        <>
          {!job.input && (
            <div className="flex items-center gap-2">
              <button type="button" className="btn btn-primary" onClick={job.record}><Mic /> Record</button>
              <input
                ref={file} type="file" accept="audio/*" hidden
                onChange={(e) => {
                  if (e.target.files) job.choose(e.target.files);
                  e.target.value = '';
                }}
              />
              <button type="button" className="btn btn-secondary" onClick={() => file.current?.click()}>
                <FileAudio /> Choose audio
              </button>
            </div>
          )}
          <TranscriptionStatus job={job} />
        </>
      )}
      <textarea
        ref={editor}
        className="min-h-24 flex-1 resize-none rounded-xl border border-border bg-bg-input p-3 text-[13px] leading-relaxed placeholder:text-fg-dim focus:border-border-strong focus:outline-none"
        aria-label={transcribing ? 'Transcript' : 'Text to speak'}
        placeholder={transcribing ? 'Your transcript will appear here' : 'What would you like to hear?'}
        value={text}
        readOnly={generating || job.input?.phase === 'transcribing'}
        onChange={(e) => {
          speech.stop();
          setText(e.target.value);
        }}
        onPaste={(e) => {
          if (transcribing && e.clipboardData.files.length) {
            e.preventDefault();
            job.choose(e.clipboardData.files);
          }
        }}
      />
      <div className="flex items-center gap-2">
        {transcribing ? (
          text && (
            <a
              className="btn btn-secondary ml-auto"
              href={`data:text/plain;charset=utf-8,${encodeURIComponent(text)}`}
              download="wingman-transcript.txt"
            >
              <Download /> Save transcript
            </a>
          )
        ) : (
          <>
            {preferences.voice(model) && (
              <label className="flex items-center gap-2">
                <span className="label">Voice</span><VoiceSelect speech={preferences} model={model} />
              </label>
            )}
            <div className="min-w-0 flex-1">
              <SpeechResult speech={speech} />
            </div>
            {!generating && (
              <button
                type="button" className="btn btn-primary" disabled={!text.trim()}
                onClick={() => speech.speak(model.id, text.trim())}
              >
                <Volume2 /> Generate speech
              </button>
            )}
          </>
        )}
      </div>
    </div>
  );
}
