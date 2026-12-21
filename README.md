# Wingman Desktop

A desktop app that serves local models and cloud providers behind one
OpenAI, Anthropic and Gemini compatible API, like Ollama or LM Studio.

- **Local models** run in-process on [wingman-engine](../wingman-engine).
  Wingman lists the models in `/v1/models` and loads them on demand.
- **Chat** opens in a new window from the menu bar. Ask questions about
  images with a vision model or generate images from a text prompt. Use
  **Settings…** (⌘, on macOS) to open or focus the shared settings window
  while keeping your chats open.
- **Cloud providers** (OpenAI, Anthropic, Gemini) are added with an API key; you
  pick which of the account's models to expose. The latest generation is
  offered and selected by default: the newest model of each current family
  (OpenAI Astra, Sol, Terra, Luna, Realtime, Realtime Whisper, Live Transcribe,
  Transcribe; Claude Fable, Opus, Sonnet, Haiku; Gemini Carbon, Neon, Helium,
  Live), so new releases appear without an app update. The
  family whitelist is in `pkg/catalog/latest.go`; every other model is one
  click away.
- **Activity** shows every request live: model, provider, endpoint, status,
  time to first token, duration and tokens.
- **Menu bar**: Wingman keeps serving with its window closed. Its menu bar
  icon (notification area on Windows) opens a popover with the endpoint, usage
  for today or the last 7 or 30 days, the models in memory (with their unload
  countdown) and the latest requests; **Settings…** opens the window on
  General. The app starts in the menu bar; its window has three views: General
  (server access and local model memory), Models (local models and cloud
  providers) and Activity.

The window is a [go-shell](../go-shell) web view; the API is
[Wingman](../wingman)'s server, configured from the app's settings.

```sh
task run      # build the UI and Wingman.app, then start it (logs in this terminal)
task install  # install to /Applications (Windows: Start Menu) and start it
task test     # Go tests (race detector) and UI type check
```

Clients use `http://127.0.0.1:4242/v1` (configurable under General):

```sh
curl http://127.0.0.1:4242/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"qwen4-35b-a3b","messages":[{"role":"user","content":"Hello!"}]}'
```

## Images in Chat

Open **Chat…** in the menu bar. In the model picker, **Vision** marks local
models that can read images. Attach, paste or drop one or more PNG, JPEG or
GIF files into the composer. Local models read the first frame of a GIF.
Follow-up messages include the images in the conversation. Switching to a
cloud model and sending a message shares that history with the provider.

Under **Generate images**, choose an image model, describe the image and
select the aspect ratio. Each prompt runs independently. Save the result
from the message or switch back to a chat model to resume your conversation.
Both kinds of requests appear in Activity.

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

Hugging Face model folders in the models folder are served automatically, with
an ID derived from the folder name (`Qwen4-35B-A3B` → `qwen4-35b-a3b`). Folders
are rescanned every 10 seconds, so a model shows up once it has been copied.
Muse DFlash-2 assistants (`<model>-assistant`) are skipped.

| Variable | Models folder |
| --- | --- |
| `WINGMAN_MODELS` | that folder |
| `WINGMAN_HOME` | `$WINGMAN_HOME/models` |
| neither | `~/.wingman/models` |

`WINGMAN_HOME` (default `~/.wingman`) also holds the packed weight cache,
`$WINGMAN_HOME/cache/weights`, and the app's settings, `$WINGMAN_HOME/desktop.json`.

Under **Models**, select a discovered model to customize it or use its switch
to disable it. Choose **Add folder…** to serve a folder from elsewhere.

Language models use 4-bit weights by default (the shipped weights for
Muse, Mistral and Inkling), a full-precision KV cache and no speculative
decoding. The model dialog shows its name, context length, idle timeout and
estimated memory. Find weights, KV cache, device and speculative decoding under
**Advanced**.

The engine reserves the whole KV cache when a model loads, and its own default
of 4,096 tokens is too short for agents. **Automatic** context picks the
longest context, up to the model's limit, whose weights and KV cache fit in
**Maximum memory** (under General; 75% of physical memory by default), from the
sizes `engine.Inspect` reports (only
full-attention layers grow past Muse's sliding window). On a 32 GB Mac that is
256K for Muse Glimmer and 64K for Qwen4 (128K with an 8-bit KV cache). Any
length up to the model's limit can be chosen by hand.

### Loading and unloading

- A language model loads on its first request. Concurrent requests wait for the same load.
- After its idle timeout (default 5 minutes) without requests it is unloaded and
  the memory is returned to the OS. Activity lists the models in memory with
  their countdown and can unload one early.
- **Models in memory** (default 1, under General) limits how many models stay
  resident.
  Loading another one first unloads the least recently used idle model, or waits
  until a busy one finishes.
- Image generation shares this limit. The engine runs one request at a time
  per image model and releases the weights after each request.
- Packed 4/8-bit weights are cached in `$WINGMAN_HOME/cache/weights`
  (`~/.wingman/cache/weights`; set `WINGMAN_HOME` to move it). The first
  load of a model packs its weights and takes much longer than later loads.

## Usage

Every finished request is counted per day and model (requests, failures,
input, output and cached tokens) in `$WINGMAN_HOME/usage.json`, which keeps a
year and is written at most every 5 seconds and on quit. Activity charts it as
a calendar and as daily tokens per model; clearing Activity leaves it alone.

## Security

The API binds to loopback by default. Web pages on other origins are rejected,
and so are DNS-rebound host names, so a website cannot use your API keys through
the local endpoint. Setting an **access token** requires it from every client
and then allows any origin, for example to serve the local network. Clients send
it as their API key: `Authorization: Bearer …`, Anthropic's `x-api-key`, or
Gemini's `x-goog-api-key` or `key` parameter.

Settings, including API keys, are stored in `$WINGMAN_HOME/desktop.json`
(`~/.wingman/desktop.json`, mode 0600). They are never sent back to the UI, and they are passed to Wingman
through the environment while its configuration is parsed, not written to disk.

## Layout

| Path | |
| --- | --- |
| `app/` | desktop entry point (go-shell window) |
| `cmd/wingmand` | the same gateway without a window |
| `pkg/settings` | settings file, validation, `WINGMAN_HOME` paths (models, weights cache) |
| `pkg/local` | load-on-demand / idle-unload manager and models folder scanner |
| `pkg/gateway` | builds the Wingman configuration and serves it, swapping it live on changes |
| `pkg/activity` | request log, token usage, daily usage file and the live event feed |
| `pkg/catalog` | lists the models of an OpenAI, Anthropic or Gemini key; latest-family whitelist |
| `pkg/server` | the UI's API (`/api/...`, server-sent events) |
| `src/` | React UI (Vite, Tailwind) |

The sibling checkouts `../wingman`, `../wingman-engine` and `../go-shell` are used
through `replace` directives in `go.mod`. Chat windows use go-shell's
`WindowOptions.Auxiliary` (commit `d8fb664` or later).

### UI development

```sh
task run:server   # gateway + unauthenticated UI API on 127.0.0.1:4243
task run:client   # Vite on http://localhost:5173, proxying /api
```
