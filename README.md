# Wingman Companion

A desktop app that serves local models and cloud providers behind one
OpenAI, Anthropic and Gemini compatible API, like Ollama or LM Studio.

- **Local models** run in-process on [wingman-engine](https://github.com/adrianliechti/wingman-engine).
  Wingman lists the models in `/v1/models` and loads them on demand.
  In **Models**, [make a smaller standalone copy](#optimized-copies)
  of a local Qwen4 or Gemma 4 snapshot, or download NVIDIA's NVFP4 releases.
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
and select a transcription model before sending audio.

```json
{"type":"session.update","session":{"type":"transcription","audio":{"input":{"transcription":{"model":"gpt-realtime-whisper"}}}}}
```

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

Wingman saves model choices, voice, aspect ratio and resolution in
`$WINGMAN_HOME/preferences.json`. The UI reads these with `GET /api/preferences`
and sends only changed fields with `PATCH /api/preferences`. This file
contains no prompts, screenshots or provider keys.

## Speech in Chat

In **Models**, click **+** beside **Local models** and find **Speech**.
Install **Whisper large-v3-turbo** to transcribe recordings, **Chatterbox
Turbo** to read English text aloud, or both. You can also connect an OpenAI
or Gemini account with speech models.

Open **Chat…** from the menu bar. **Speech settings** lets you choose a
transcription model, a read-aloud model and a cloud voice. Each choice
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

Generate a 24 kHz WAV with the built-in voice, then transcribe it with
automatic language detection.

```sh
curl -f http://127.0.0.1:4242/v1/audio/speech \
  -H 'Content-Type: application/json' \
  -d '{"model":"chatterbox-turbo","input":"The train to Paris leaves at nine.","response_format":"wav"}' \
  -o speech.wav

curl -f http://127.0.0.1:4242/v1/audio/transcriptions \
  -F model=whisper-large-v3-turbo -F file=@speech.wav -F response_format=verbose_json
```

Each audio request is limited to 25 MiB including form fields. Chat converts
recordings to mono 16 kHz WAV using the web view's audio decoder. For direct
local API calls, WAV input and WAV or PCM output work out of the box. An
optional `ffmpeg` on Wingman's `PATH` adds compressed audio input and MP3,
AAC, Opus and FLAC output. For subtitles, request `srt` or `vtt` from Whisper.

The Chatterbox download includes the separate Perth audio watermark weights.
If you link an existing checkpoint, its model dialog shows whether the
watermark is available. For a custom voice, the local API accepts a
`data:audio/wav;base64,…` reference longer than five seconds and up to a
minute in the `voice` field. Use a recording you have permission to use.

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

In **Models**, click **+** next to **Local models** to open the built-in
Hugging Face catalog. Hover over an action icon to see its name.

Compare the two columns in **Download models**. **Download** is the disk
space for the published files. **Weights** estimates the smallest supported
weight layout for the default device. Allow extra room for context, images,
optional assistants and temporary buffers. An assistant's **+** amount is
in addition to its base model. The catalog also shows free space on the
models volume when available.

Under **Chat and vision**, the Gemma 4 26B A4B and 31B instruction
models and Qwen4 35B A3B support local conversion. **NVIDIA NVFP4** lists
the prequantized releases for the same three sizes. The GPU can use their
stored weights directly. Download size and memory use can differ substantially.
For example, NVIDIA Gemma 4 31B needs about 31.5 GB just for the decoder.
The larger Google download can use about 19.2 GB with 4-bit weights.
You can close Settings while a download runs. Pause and resume from the
same dialog, including after quitting the app. One download runs at a time.

Wingman verifies the files against the engine's pinned SHA-256 checksums
in a hidden partial folder. It moves the completed snapshot into place and
rescans immediately. Downloads never overwrite existing folders. For Muse, install
the matching base model before downloading its optional DFlash-2 assistant.

To uninstall a model, click its trash icon in **Download models** and confirm
**Move to Trash**. Wingman unloads idle models, removes the selected folder
and clears its custom settings. Active requests block removal. Muse assistants
can be removed separately. The shared weight cache stays in place.

The trash icon appears only for catalog folders whose files match the expected
paths and sizes. A folder icon marks a link, missing or extra files, or a size
mismatch. Manage those folders directly on disk.

Wingman scans the models directory every 10 seconds and follows symlinks
to Hugging Face snapshots and Wingman packages. The folder or link name supplies the default
model ID (`Qwen4-35B-A3B` → `qwen4-35b-a3b`). Muse DFlash-2 assistants
(`<model>-assistant`) are skipped.

| Variable | Models folder |
| --- | --- |
| `WINGMAN_MODELS` | that folder |
| `WINGMAN_HOME` | `$WINGMAN_HOME/models` |
| neither | `~/.wingman/models` |

To use a model stored elsewhere on macOS or Linux, link its folder into
the models directory. For example, with the default directory you can run

```sh
mkdir -p "$HOME/.wingman/models"
ln -s "/Volumes/Models/Qwen4-35B-A3B" "$HOME/.wingman/models/Qwen4-35B-A3B"
```

Removing the link stops serving that model after the next scan and leaves
the original files alone. Restoring the same link brings back saved settings.

`WINGMAN_HOME` (default `~/.wingman`) also holds the packed weight cache,
`$WINGMAN_HOME/cache/weights`, and the app's settings, `$WINGMAN_HOME/desktop.json`.

Under **Models**, select a row to edit the model. The number beside it
estimates memory use when loaded. You can reset discovered models to their
defaults or remove an external folder from Wingman without deleting its files.

### Suggested settings

Open a local model in **Models**. The bar shows the current estimate.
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
   directory and click **Optimize…**. Choose a new folder name. The name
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
Manage these folders on disk. The catalog's trash controls apply only to
matching downloads.

### Runtime settings

Ordinary language models default to 4-bit weights, a full-precision KV
cache and no speculative decoding. Muse, Mistral and Inkling use shipped
weights by default. Packages and NVIDIA releases always use their stored
weight layout. **Advanced** still lets you change the KV cache, device
and supported speculative decoding settings.

On original routed Qwen4 and Gemma 4 models, **Dense weights**, **Routed
experts** and **Expert group size** configure loading without creating a
standalone package. Changing precision or group size may create a large
additional weight cache on first use. On GPU, **GPU expert cache** can
limit resident expert storage for these families, including their packaged
and NVFP4 variants. Try **4 GiB** for NVIDIA Qwen4 on a 32 GB Mac. Smaller
limits may slow generation. The memory budget still counts the full
decoder because offloaded weights can use system memory.

The engine reserves the whole KV cache when a model loads, and its own default
of 4,096 tokens is too short for agents. **Automatic** context picks the
longest context reported by `engine.Inspect` whose weights and KV cache fit in
**Maximum memory**. This defaults to 75% of physical memory. Only
full-attention layers grow past Muse's sliding window. On a 32 GB Mac that is
256K for Muse Glimmer and 64K for Qwen4 (128K with an 8-bit KV cache). Any
length up to the model's limit can be chosen by hand.

### Loading and unloading

- A language or speech model loads on its first request. Concurrent requests
  wait for the same load. Speech models use their original weights and fixed
  context, with device and idle timeout configurable in **Models**.
- After its idle timeout (default 5 minutes) without requests it is unloaded and
  the memory is returned to the OS. **General** lists the models in memory with
  their countdown and can unload one early.
- Language, image and speech models share the **Maximum memory** budget in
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
  (`~/.wingman/cache/weights`; set `WINGMAN_HOME` to move it). The first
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
| `pkg/download` | resumable downloads and pinned manifests from wingman-engine |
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
