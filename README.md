# Wingman Companion

A desktop app that serves local models and cloud providers behind one
OpenAI, Anthropic and Gemini compatible API, like Ollama or LM Studio.

- **Local models** run in-process on [wingman-engine](https://github.com/adrianliechti/wingman-engine).
  Wingman lists the models in `/v1/models` and loads them on demand.
  **Models → Discover** shows available families and [cached downloads](#hugging-face-cache).
  In **Installed**, choose a version, change how it runs or
  [make a smaller standalone copy](#optimized-copies) of Qwen4 or Gemma 4.
- **Chat** opens in a new window from the menu bar. Dictate a message,
  listen to a reply, transcribe a recording or generate speech. You can
  also ask about images with a vision model or generate images. Use
  **Settings…** (⌘, on macOS) to open or focus the shared settings window
  while keeping your chats open.
- **[Quick Entry](#quick-entry)** opens a small prompt over the current app.
  Select a screen area to include a screenshot, then send to a new Chat.
- **Cloud providers** (OpenAI, Anthropic, Gemini) connect with an API key.
  Wingman uses the newest stable release available to the key for each
  supported family. It skips `latest` aliases, dated snapshots and previews.
  Accounts with limited access can use older families. Wingman refreshes
  connected accounts in the background at startup and when you edit them.
  Open a provider in **Models** to refresh its catalog or remove the account.
- **General** shows the local endpoint, usage charts, models in memory and
  live requests. Each request includes the model, provider, endpoint, status,
  time to first token, duration and token counts. Use the sliders icon to
  adjust the API port and memory budget.
- **Menu bar** keeps Wingman available with its window closed. Click the icon
  (in the notification area on Windows) to see the endpoint, recent usage,
  loaded models and latest requests. **Settings…** opens **General**.
  Switch to **Models** to manage local models and cloud providers.

[go-shell](https://github.com/adrianliechti/go-shell) provides the web view.
The app's settings configure the [Wingman](https://github.com/adrianliechti/wingman) API server.

## Install

The package name is `wingman-companion`. Both installers add an app named
**Wingman**.

On an Apple silicon Mac running macOS 26 Tahoe or later, install the Homebrew cask.

```sh
brew install --cask adrianliechti/tap/wingman-companion
```

Wingman is self-signed. The cask verifies the installed app's bundle ID
and signing certificate before clearing the download quarantine flag on
`Wingman.app` only. This skips [Gatekeeper's first-launch check](https://support.apple.com/en-us/102445)
for that app. Only install from a tap you trust. Direct downloads may
still trigger a macOS verification warning.

On x64 Windows, add the Scoop bucket once, then install the app and open
**Wingman** from the Start Menu.

```powershell
scoop bucket add adrianliechti https://github.com/adrianliechti/scoop-bucket
scoop install adrianliechti/wingman-companion
```

### Build from source

Install Go 1.27.5 or later, Node.js with built-in TypeScript support and
[Task](https://taskfile.dev/). On macOS, install the Xcode command line tools.
Go downloads Wingman, the engine, its server module and go-shell at the
versions pinned in [go.mod](go.mod). Only this repository needs to be cloned.

On macOS, run `task setup:signing` once to create **Wingman Companion**
in your Keychain. Local builds and snapshots reuse this key so
macOS can recognize Wingman across rebuilds. macOS may ask you to grant
screen recording or microphone access again when you first switch identities.
You can also set `WINGMAN_MACOS_IDENTITY` to a signing certificate's
40-character fingerprint. Without either, local builds use ad hoc signing.

```sh
task run      # build the UI and Wingman.app, then start it (logs in this terminal)
task install  # install to /Applications (Windows: Start Menu) and start it
task test     # Go race tests, UI tests and type check
```

Clients on this computer can use `http://127.0.0.1:4242/v1` without an API key.

```sh
curl http://127.0.0.1:4242/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"qwen4-35b-a3b","messages":[{"role":"user","content":"Hello!"}]}'
```

## Realtime WebSockets

For a voice conversation, connect to
`ws://127.0.0.1:4242/v1/realtime?model=gpt-realtime-2.1`. Gemini Live models
such as `gemini-4-live` use the same OpenAI-compatible endpoint. Use a model
from the connected account. The gateway sends `session.created` and
`conversation.created`, then connects upstream on the first turn.

For streaming transcription, connect to `/v1/realtime?intent=transcription`
and select a transcription model before sending audio. With Voxtral Mini
Realtime installed, send the following once you receive `session.created`.

```json
{"type":"session.update","session":{"type":"transcription","audio":{"input":{"transcription":{"model":"voxtral-mini-4b-realtime-2602"},"turn_detection":null}}}}}
```

After `session.updated`, send `input_audio_buffer.append` events with
base64-encoded mono 24 kHz little-endian PCM16 in `audio`. Send
`input_audio_buffer.commit` at the end of each utterance. Voxtral detects
the language and streams `conversation.item.input_audio_transcription.delta`
events, then a `completed` event with the full transcript. The same socket
can carry multiple utterances. For a connected cloud account, select its
transcription model, such as `gpt-realtime-whisper`.

**General** shows each WebSocket session as one request with token counts
when the provider reports them. Chat uses the file and speech endpoints below.

## Quick Entry

Open **Settings → Desktop** and click **Try Quick Entry**, or choose
**Quick Entry…** from the Wingman menu. For keyboard access from any app,
turn on **Global shortcut**. It starts off. The default is **⌥ Space** on
macOS and **Ctrl + Alt + Space** on Windows. Click the displayed shortcut
and press a new combination to change it. If another app has that shortcut,
the previous one stays active. Wingman must be running.

Choose a model at the top of the prompt. **Enter** sends the message to a
new Chat. **Shift + Enter** adds a line. **Esc** hides the prompt and keeps
the draft until you send it or quit Wingman.

Choose **Select area** to hide the prompt and drag a rectangle over the
screen. **Esc** cancels the selection. On macOS, allow Wingman under
**System Settings → Privacy & Security → Screen & System Audio Recording**
if prompted. You can replace the area or remove it with **×** before sending.
If a replacement fails or you cancel the selection, the previous image stays
attached. If Chat fails to open, the draft stays in Quick Entry.
Use a local model that supports images to keep the screenshot on your device.
Sending with a cloud model shares the screenshot with the named provider.

Wingman saves the shortcut in `$WINGMAN_HOME/quick-entry.json`. The file
contains only the key combination and whether it is enabled.

Quick Entry and new Chat windows share the last chat model. An open draft
keeps its own selection. Choosing an image or speech tool in Chat leaves
the last chat model available to Quick Entry. The picker groups models by
provider and displays readable names. API requests still use the model IDs.

Wingman saves model choices, local and cloud voices, aspect ratio and resolution in
`$WINGMAN_HOME/preferences.json`. The UI reads these with `GET /api/preferences`
and sends only changed fields with `PATCH /api/preferences`. This file
contains no prompts, screenshots or provider keys.

## Speech in Chat

In **Models → Discover**, install **Voxtral Realtime** or **Whisper Large
v3 Turbo** for transcription. Install **Voxtral TTS** to read text aloud
with one of 20 preset voices. The [Voxtral TTS model and voices](https://huggingface.co/mistralai/Voxtral-4B-TTS-2603#license)
use the CC BY-NC 4.0 license. You can also connect a cloud account
with speech models.

Open **Chat…** from the menu bar. **Speech settings** lets you choose a
transcription model, a read-aloud model and a voice. Each choice
defaults to a local model when available. With a cloud model, transcribing
sends the recording to the named provider and reading aloud sends the
selected reply.

- Click the microphone to dictate, then **Stop and transcribe**. You can
  also attach, paste or drop an audio file in the composer and click
  **Transcribe**. Edit the resulting text before sending it. The conversation
  receives the text only. Press Escape to discard a recording. After ten
  minutes, recording stops and waits for you to transcribe or discard it.
- Click **Read aloud** below a completed reply to listen, pause or save a WAV.
- Choose a transcription or speech model in the model picker to
  work without a chat model. The two tools share editable text, so you can
  correct a transcript and read it back. Save a transcript as a text file.
  Switching back to chat restores your conversation and draft.

### Speech API

Generate a 24 kHz WAV with a Voxtral preset, then transcribe it with
automatic language detection.

```sh
curl -f http://127.0.0.1:4242/v1/audio/speech \
  -H 'Content-Type: application/json' \
  -d '{"model":"voxtral-4b-tts-2603","voice":"casual_male","input":"The train to Paris leaves at nine.","response_format":"wav"}' \
  -o speech.wav

curl -f http://127.0.0.1:4242/v1/audio/transcriptions \
  -F model=voxtral-mini-4b-realtime-2602 -F file=@speech.wav -F response_format=json
```

Each audio request is limited to 25 MiB including form fields. Chat converts
recordings to mono 16 kHz WAV using the web view's audio decoder. For direct
local API calls, WAV input and WAV or PCM output work out of the box. An
optional `ffmpeg` on Wingman's `PATH` adds compressed audio input and MP3,
AAC, Opus and FLAC output. For subtitles, request `srt` or `vtt` from Whisper.

Use `stream=true` to receive incremental text from Voxtral Realtime.
It detects the language automatically and accepts no prompt. Whisper also
supports a language hint and prompt. Local synthesis accepts preset names
only. Keep the `voice_embedding` folder with the Voxtral TTS checkpoint.

## Embeddings, reranking and decisions

These models appear in **Installed** and `/v1/models`. Use their dedicated
API endpoints. Chat only offers models that can respond in the selected tool.

```sh
curl -f http://127.0.0.1:4242/v1/embeddings \
  -H 'Content-Type: application/json' \
  -d '{"model":"mistral-multimodal-embed-1b","input":["a sailboat","a small yacht"]}'

curl -f http://127.0.0.1:4242/v1/embeddings \
  -H 'Content-Type: application/json' \
  -d '{"model":"jina-embeddings-v5.1-omni-small","task":"retrieval","prompt_name":"query","input":"a sailing trip"}'

curl -f http://127.0.0.1:4242/v1/rerank \
  -H 'Content-Type: application/json' \
  -d '{"model":"jina-reranker-v3.5","query":"boat","documents":["a sailboat","a train"],"top_n":1}'

curl -f http://127.0.0.1:4242/v1/decisions \
  -H 'Content-Type: application/json' \
  -d '{"model":"jina-decision-v1","state":"a sailboat","questions":{"kind":{"type":"choice","criteria":{"sea":"Watercraft","rail":"Rail vehicle"}}}}'
```

Local multimodal embeddings accept inline images as
`{"image":"data:image/png;base64,…"}` and preselected video frames as
`{"video":["data:image/jpeg;base64,…"],"fps":1}`. Jina Omni also accepts
`{"audio":[…]}` with normalized 16 kHz samples. The local gateway accepts
up to 32 MiB per request and 64 megapixels across the batch. It reads
media from the request body only.

## Images in Chat

Open **Chat…** in the menu bar and choose a model that can read images.
Attach, paste or drop one or more PNG, JPEG or
GIF files into the composer. Local models read the first frame of a GIF.
Follow-up messages include the images in the conversation. Switching to a
cloud model and sending a message shares that history with the provider.

Click **×** on a screenshot or attachment in Chat to leave it out of future
requests. If a reply is in progress, stop it first. When switching to a
cloud or text-only model, **Remove chat images** clears all images from
the conversation. The questions and replies stay visible. Removing an image
cannot recall data already sent to a provider.

If the model rejects a message before replying, Chat keeps it out of
follow-ups. Remove a rejected image and choose **Retry** to send the text
alone, or choose **Edit** to change the prompt or model.

Choose an image model in Chat, describe the image and
select the aspect ratio. Each prompt runs independently. Save the result
from the message or switch back to a chat model to resume your conversation.
Both kinds of requests appear in **General**.

For local generation, put a complete Qwen-Image-2.1 or Turbo Diffusers
snapshot in the models folder. Keep `model_index.json` and its component
directories together. The default resolution is 0.5K (512 × 512 for a
square). You can also choose 1K or 2K. Under **Models**, GPU users can
reduce memory use by packing diffusion weights to 8 or 4 bits. CPU generation
uses the original weights. Local generation accepts text prompts only.

API clients can send inline base64 image data URLs as `image_url` parts
to `/v1/chat/completions`. To generate a PNG, call `/v1/images/generations`
and decode `data[0].b64_json` from the response.

```sh
curl http://127.0.0.1:4242/v1/images/generations \
  -H 'Content-Type: application/json' \
  -d '{"model":"qwen-image-2.1-turbo","prompt":"A paper kite over Lake Zurich","aspect_ratio":"3:2","resolution":"0.5K"}'
```

## Models folder

**Models → Installed** groups local releases by family. Open a row to
see its API name, choose a version or open **Settings…**. Selecting a
version here changes which files and settings you’re looking at. Each
installed version keeps its own API name. You can still use them all.
Cloud accounts appear below the local models.

**Discover** shows families you can add. Open an installed family to add
another version. **Ready from cache** means the required files appear
to be available on disk. **Install from cache** verifies and reuses them.
Download size is the remaining network transfer. The weight estimate in
an expanded row covers the smallest supported layout on the default
device. Allow room for context, images, optional helpers and buffers.
**Installed** estimates memory for the current settings.

Gemma 4 26B A4B, Gemma 4 31B and Qwen 4 35B A3B each offer a source
checkpoint and a prequantized NVIDIA NVFP4 version. For example, NVIDIA
Gemma 4 31B needs about 31.5 GB for the decoder. The larger Google download
can use about 19.2 GB with 4-bit weights.

One model installs at a time. Wingman checks the engine’s pinned SHA-256
checksums in a hidden partial folder, publishes the completed folder
and scans it immediately. You can close Settings while a download runs.
Pause and resume from the model row, including after restarting Wingman.

Choose **Remove…** on an installed version and confirm **Move to Trash**
to unload it, remove that folder and clear its custom settings. Active
requests block removal. Muse helpers can be removed separately. Wingman
offers removal only for catalog folders with the expected files and sizes.
Manage links, modified folders and other models directly on disk.

### Hugging Face cache

Wingman shares the [Hugging Face Hub cache](https://huggingface.co/docs/hub/local-cache).
It uses `models--owner--repo/snapshots/<revision>/`, preserves nested
repository paths, and leaves `refs/main` alone. Only the files pinned
by the engine are required. The Wingman folder can have a different
layout, for example when a tokenizer from `tokenizer-compat/` must
sit next to the weights.

Wingman uses hard links when possible. Editing a linked file in place
changes both copies, so treat downloaded weights as read-only. A separate
volume can require a full copy. Removing a model from Wingman leaves
the Hub cache intact and may free little disk space. Existing manual
installs keep working without moving any files.

The following [Hub settings](https://huggingface.co/docs/huggingface_hub/en/package_reference/environment_variables)
are read from the environment of the running app or `wingmand` process.

| Variable | Behavior |
| --- | --- |
| `HF_HUB_CACHE` | Hub directory. Falls back to `HUGGINGFACE_HUB_CACHE`, then `$HF_HOME/hub`. |
| `HF_HOME` | Defaults to `$XDG_CACHE_HOME/huggingface` or `~/.cache/huggingface`. |
| `HF_HUB_OFFLINE=1` | Restrict model installs to verified local files. |
| `HF_TOKEN` | Access gated repositories on `https://huggingface.co`. Falls back to `HUGGING_FACE_HUB_TOKEN` and the token file. |
| `HF_TOKEN_PATH` | Token file, normally `$HF_HOME/token`. |
| `HF_HUB_DISABLE_IMPLICIT_TOKEN=1` | Send no stored token. |
| `HF_ENDPOINT` | Alternate Hub base URL. Wingman does not forward the Hub token to mirrors or storage hosts. |
| `HF_HUB_DOWNLOAD_TIMEOUT` | Maximum seconds without network progress, default 30. |
| `HF_HUB_DISABLE_SYMLINKS=1` | Publish regular files in Hub snapshots. |

`HF_DATASETS_CACHE` controls the [Datasets cache](https://huggingface.co/docs/datasets/en/cache)
for processed data. It has no effect on model downloads.

### Scanned folders

Wingman scans the models directory every 10 seconds and follows symlinks
to Hugging Face snapshots and Wingman packages. The folder or link name supplies the default
model ID (`Qwen4-35B-A3B` → `qwen4-35b-a3b`). Muse DFlash-2 assistants
(`<model>-assistant`) are skipped.

| Variable | Models folder |
| --- | --- |
| `WINGMAN_MODELS` | that folder |
| `WINGMAN_HOME` | `$WINGMAN_HOME/models` |
| neither | `~/.wingman/models` |

On macOS or Linux you can also link a compatible snapshot directly.
For example, with the pinned Mistral embedding snapshot already cached,
run the following once if the model is absent from Installed.

```sh
models="${WINGMAN_MODELS:-${WINGMAN_HOME:-$HOME/.wingman}/models}"
hub="${HF_HUB_CACHE:-${HUGGINGFACE_HUB_CACHE:-${HF_HOME:-${XDG_CACHE_HOME:-$HOME/.cache}/huggingface}/hub}}"
snapshot="$hub/models--mistralai--Mistral-Multimodal-Embed-1B/snapshots/bfdaf7bd6fd65a1c3c5cbb3cecf884ce153751ff"
mkdir -p "$models"
test -d "$snapshot" && ln -s "$snapshot" "$models/Mistral-Multimodal-Embed-1B"
```

Removing the link stops serving that model after the next scan and leaves
the original files alone. Restoring the same link brings back saved settings.

`WINGMAN_HOME` (default `~/.wingman`) also holds the packed weight cache,
`$WINGMAN_HOME/cache/weights`, and the app's settings, `$WINGMAN_HOME/desktop.json`.

In **Installed**, expand the row and choose **Settings…** to edit a model. The number beside it
estimates memory use when loaded. You can reset discovered models to their
defaults or remove an external folder from Wingman without deleting its files.

### Suggested settings

Open **Settings…** for a local model. The bar shows the current estimate.
**Use suggestion** previews settings for this model and the selected device.
Click **Save** to keep them or close the dialog to discard the changes.
**Advanced** shows the individual controls. Changing weight precision can
create a separate disk cache on first load.

Wingman uses **General → Local settings → Maximum memory** and, for a GPU,
the smaller of that budget and the Metal recommended working set or CUDA
device capacity. It aims to leave 10% of that limit, up to 2 GiB, for
temporary buffers. **Tight** means the estimate leaves less room. **Over**
means it exceeds the limit. These are estimates for one model. They do
not measure current free memory or guarantee that a model will load.
If the relevant memory information is unavailable, manual controls remain
available without a device-specific suggestion.

For chat, Wingman tries to keep a context you selected. On **Automatic**
it first targets 32K tokens or the model's limit, whichever is smaller.
It tries full-precision KV first, then 8-bit and 4-bit KV, then shorter
contexts. Within each choice it prefers higher precision among the
supported packed weights. Any remaining room can extend the automatic
window. Wingman may propose a specific length to leave space for buffers.
Suggestions preserve the device, speculative decoding and idle timeout.
For images, Wingman checks the original weights before trying GPU compression.

For example, on a 32 GiB M4 with the default 75% budget, Qwen4 35B A3B
gets a **Mixed precision** suggestion with INT8 dense layers, INT4 experts
in groups of 64 and a 32K context. The estimated 22.9 GB includes the KV
cache. Choosing 128K can lead to an 8-bit KV suggestion instead.

### Optimized copies

1. In **Models**, open an original Qwen4 or Gemma 4 model in the scanned
   directory and choose **Settings… → Optimize…**. Choose a new folder name. The name
   also determines the new model's default API ID.
2. Review the suggested copy. **Advanced** lets you change precision,
   expert groups and the Qwen4 lookup table. **Mixed** uses INT8 dense
   layers and INT4 experts. Groups of **32** trade more storage and
   memory for finer quantization than groups of **64**. Qwen4 also offers
   **Balanced**, which keeps selected layers in INT8.
3. Qwen4 suggestions use an INT4 table. The original BF16 table is
   40.96 GB. FP8 takes 20.48 GB and INT4 takes 12.80 GB. The table stays
   on disk. Mixed precision, groups of 64 and the INT4 table give a
   Qwen4 35B A3B copy of about **35.7 GB** with **21.5 GB** of decoder weights.
4. Check the preview and free space. If the copy is too large for the disk,
   Wingman checks whether a smaller 4-bit copy would fit and offers it
   when available. Click **Create copy** to start writing. The
   source stays in place, so the copy needs additional disk space. Reduced
   precision can change answers. Compare both models on your own prompts.

Context and KV precision in the preview illustrate the expected memory use.
You can choose both independently on the new model.

Under **Advanced**, **Calibrate to a memory budget** measures which dense layers benefit from
INT8 on up to 256 tokens of your sample text. The decoder budget in MiB
excludes the lookup table, KV cache, vision, optional predictor and temporary
buffers. The preview shows the INT4 to INT8 range without running inference.
Creating the copy runs calibration on the selected device and needs memory
for the larger INT8 reference. Sample text stays local and is never saved.

You can close Settings while the operation runs. Reopen **Models** to see
progress or cancel. Quitting the app cancels unfinished work. Pause any
download first. Wingman writes one temporary copy, verifies it and moves
it into place. It reuses existing weight cache entries without adding
another cache copy. Cancelling discards the unfinished copy.

The new model appears with a **Package** badge. Move its entire folder,
including `wingman.json` and `weights-*.wm`, to use it on another machine.
**Verify files** checks the contents again. Only open packages you trust.
Manage these folders on disk. Wingman can move only matching downloads to the Trash.

### Runtime settings

Wingman uses Metal or CUDA when detected by this build. Most language
models start with 4-bit weights and full-precision KV. Muse and Inkling
use their shipped weights. Mistral 5 Nano uses 8-bit dense layers on
CUDA or when the original layout is tight at 32K. On Metal, Qwen 4
can use 8-bit KV and larger expert groups to fit a longer context.
Packages and NVIDIA releases retain their stored weights.

**Muse Glimmer 1.5** has an optional [DFlash-2 assistant](https://github.com/adrianliechti/wingman-engine/blob/d3699236858834942f9511dfec19ebe320a93fc3/docs/models/muse-glimmer-1.5.md).
Choose **INT4** or **NVFP4** in **Installed** and install that version’s helper
under **Faster generation**. The [assistant](https://huggingface.co/docs/transformers/model_doc/muse_glimmer_assistant)
uses intermediate results from Muse to propose several tokens in parallel.
Muse verifies the proposals and decides how many to keep. This can speed up
predictable output such as code. The extra work can slow less predictable
requests. Only Muse appears in the chat picker.

For a newly discovered GPU model, Wingman enables the seven-proposal tree
when a compatible helper is present and the pair fits a 32K context with
full-precision KV and room for buffers. Allow roughly 1.9 GB extra for INT4
or 2.0 GB for NVFP4. The engine can use a shorter chain for short prefixes.
CPU runs and models without a matching helper use ordinary decoding.
**Faster generation** changes the setting for just that version. Existing
custom settings stay in effect until changed or reset. The predictors in
Qwen, Mistral and Inkling remain opt-in under **Advanced**.

On original routed Qwen4 and Gemma 4 models, **Dense weights**, **Routed
experts** and **Expert group size** configure loading without creating a
standalone package. Changing precision or group size may create a large
additional weight cache on first use. On GPU, **GPU expert cache** can
limit resident expert storage for these families, including their packaged
and NVFP4 variants. Try **4 GiB** for NVIDIA Qwen4 on a 32 GB Mac. Smaller
limits may slow generation. The memory budget still counts the full
decoder because offloaded weights can use system memory.

The engine reserves the KV cache when it loads a model. **Automatic**
selects the longest reported context that fits **Maximum memory**, which
defaults to 75% of physical memory. New GPU configurations for Muse, Qwen 4
and Mistral 5 Nano start at up to 128K tokens, accounting for the device
limit and temporary buffers. Choose a different length in **Settings…**.

### Loading and unloading

- Each model loads on its first request. Concurrent requests wait for
  the same load. Speech, embedding and reranking models use the original
  weights. You can change their device and idle timeout in **Settings…**.
- After its idle timeout (default 5 minutes) without requests it is unloaded and
  the memory is returned to the OS. **General** lists the models in memory with
  their countdown and can unload one early.
- Local models share the **Maximum memory** budget in
  **General** → **Local settings**.
  Wingman keeps as many models loaded as their estimates allow. It unloads
  the least recently used idle models to make room, waiting for busy models
  when necessary. A model with an unknown estimate or an estimate above the
  budget runs alone. The old `max_loaded` setting is ignored.
- Estimates cover weights, the selected context cache and reported draft
  weights. Image model estimates account for diffusion weight packing.
  Actual use varies with temporary buffers and device overhead.
- The engine runs one request at a time
  per image model and releases the weights after each request.
- On-demand 4/8-bit conversions are cached in `$WINGMAN_HOME/cache/weights`
  (`~/.wingman/cache/weights` by default). The first
  load of an original model can take much longer than later loads.
  Standalone packages load without the original snapshot or this cache.

## Usage

Every finished request is counted per day and model (requests, failures,
input, output and cached tokens) in `$WINGMAN_HOME/usage.json`, which keeps a
year and is written at most every 5 seconds and on quit. **General** shows a
calendar and daily tokens per model. Clearing requests leaves this history intact.

## Security

The desktop app and `wingmand` bind the gateway only to `127.0.0.1`. Change
the port in **General** → **Local settings**. Older `server.address` entries
keep their port. Wingman ignores the old `server.token` and omits it the next
time you save settings.

Other programs on this computer can use the configured providers without a
gateway key. The gateway rejects non-local Host and Origin headers on both
HTTP requests and WebSocket upgrades.

Settings, including cloud provider API keys, are stored in `$WINGMAN_HOME/desktop.json`
(`~/.wingman/desktop.json`, mode 0600). The UI receives a hint for each
saved provider key. Wingman reads the keys through environment variables
while parsing its temporary gateway configuration.

Cloud accounts only require a `type` and `token`. Wingman ignores old
provider `models` lists and omits them when saving settings. Background
refreshes leave `desktop.json` unchanged. The last successful catalog for
each key is cached separately in `$WINGMAN_HOME/cache/desktop-models.json`
so the gateway can start immediately and keep its list during outages.

Wingman respects existing `"disabled": true` entries for both local models
and cloud accounts. To restore one, remove that field and restart Wingman.

## Layout

| Path | |
| --- | --- |
| `app/` | desktop entry point (go-shell window) |
| `cmd/wingmand` | the same gateway without a window |
| `pkg/settings` | settings file, validation, `WINGMAN_HOME` paths (models, weights cache) |
| `pkg/local` | load-on-demand / idle-unload manager and models folder scanner |
| `pkg/gateway` | builds the Wingman configuration and serves it, swapping it live on changes |
| `pkg/activity` | request log, token usage, daily usage file and the live event feed |
| `pkg/catalog` | filters the account's models by family and release |
| [`wingman-engine/pkg/download`](https://github.com/adrianliechti/wingman-engine/tree/d3699236858834942f9511dfec19ebe320a93fc3/pkg/download) | pinned model catalog, resumable downloads and Hugging Face cache |
| `pkg/server` | the UI's API (`/api/...`, server-sent events) |
| `src/` | React UI (Vite, Tailwind) |

### UI development

```sh
task run:server   # gateway + unauthenticated UI API on 127.0.0.1:4243
task run:client   # Vite on http://localhost:5173, proxying /api
```

### Desktop releases

Run [GoReleaser](https://goreleaser.com/) v2 on an Apple silicon Mac with
the [source build tools](#build-from-source). The build embeds the UI,
packages `Wingman.app` for macOS arm64
and cross-compiles `Wingman.exe` for Windows x64.

```sh
task release:snapshot  # build, verify and render both manifests locally
```

The ZIPs, SHA-256 checksums, `Casks/wingman-companion.rb` and
`wingman-companion.json` go into `app/build/release/`. Snapshots use local
signing and require no GitHub token. To test release signing on a clean
tag without uploading anything, run `task release -- --skip=publish,announce`.

To publish from a clean, tagged checkout (for example `v1.2.3`), set
`GITHUB_TOKEN` with write access to `adrianliechti/wingman-companion`,
`adrianliechti/homebrew-tap` and `adrianliechti/scoop-bucket`. Run
`task release` to upload the archives and checksums to GitHub Releases
and update both package repositories.

Release builds always use the **Wingman Companion** certificate pinned in
`scripts/macos-release-identity`, regardless of local signing settings.
On another release Mac, import that certificate and its private key.
Running `task setup:signing` there creates a different fingerprint. The
publisher verifies the signature and bundle ID inside the ZIP before
updating the cask. The app is not notarized by Apple.
