# Even Hub IRC Client for `soju` (`soju-evenhub`) — Design Spec

**Date:** 2026-12-10
**Status:** Draft (Approved Design, Pending Final Spec Review)

## 1. Overview

An Even Realities G2 smart glasses IRC client designed to work with [`soju`](https://codeberg.org/emersion/soju) (Go IRC bouncer) alongside web clients like [`gamja`](https://codeberg.org/emersion/gamja).

The system delivers two Even Hub experiences packaged into a single `.ehpk`, backed by a lightweight standalone Go companion service:

- **Dashboard Widget + Push Notifications:** Glanceable unread/mention summary on the G2 Dashboard (`Card` 352×288 and `Expanded` 576×288) plus push notifications for IRC mentions and DMs.
- **Interactive Glasses Plugin:** Real-time IRCv3 chat over WebSocket directly to `soju`, channel/DM switching, scrollable `CHATHISTORY`, and hold-to-speak voice replies (transcribed via the Go companion's Whisper/OpenAI-compatible STT endpoint).

### Goals & Scope (v1)

- Keep `soju` completely unmodified.
- Support direct IRCv3 over WebSocket (`wss://`) from the Plugin WebView to `soju`.
- Provide a standalone Go companion binary (`companion/`) for HTTPS endpoints that `soju` does not natively expose: Dashboard Widget JSON (`GET /api/widget`), Push Notifications (`POST /api/notify`), Pairing (`POST /api/pair`), and Speech-to-Text (`POST /api/stt`).
- Support hold-to-speak (`LONG_PRESS_EVENT` → `LONG_PRESS_RELEASE_EVENT`) using the G2 glasses microphone (or phone microphone) with a configurable send mode (Preview & confirm by default, or Instant send).
- Provide a phone WebView settings page for connection, widget, and voice configuration.

### Non-Goals (v1)

- Quick preset replies (explicitly excluded from v1).
- Modifying or forking `soju` or `gamja`.
- Custom IRC server/bouncer implementation (delegated to `soju`).
- Image/media attachments in IRC chat.

---

## 2. System Architecture

```text
Even G2 Glasses ◄──BLE──► Even Realities App (Phone)
                            ├── WebView (Plugin) ──WSS (IRCv3)──► soju (unmodified)
                            │                    └──HTTPS (/api/pair, /api/stt)──► Go Companion
                            └── Native Scheduler ──HTTPS (/api/widget, /api/notify)──► Go Companion ──IRC/WS──► soju
```

### Repository Layout

```text
/home/zoa/projects/even/irc/
├── companion/                  # Standalone Go companion service (soju-evenhub)
│   ├── cmd/soju-evenhub/       # Entrypoint, flags/env config, HTTP server
│   ├── internal/
│   │   ├── store/              # SQLite-backed pairing & notification cursor store
│   │   ├── ircclient/          # Lightweight IRCv3/WS client for querying soju
│   │   ├── widget/             # Widget payload builder & 512-byte budget formatter
│   │   ├── notify/             # Mention/DM detection & deduplication
│   │   ├── stt/                # PCM→WAV encoder & OpenAI-compatible Transcriber
│   │   └── httpapi/            # HTTP handlers, auth middleware, CORS
│   └── go.mod
├── plugin/                     # Even Hub G2 App (Vite + TypeScript)
│   ├── app.json                # Even Hub manifest (permissions, network whitelist, min_sdk_version 0.0.16)
│   ├── index.html              # Phone WebView settings UI shell
│   ├── public/widget/          # Dashboard Widget bundle
│   │   ├── manifest.json
│   │   ├── layout.json
│   │   ├── fixture.json
│   │   └── icon.png            # 24×24 status icon
│   └── src/
│       ├── irc/                # IRCv3 parser, CAP/SASL/CHATHISTORY/MARKREAD client, state store
│       ├── audio/              # PCM capture buffer, WAV framing, /api/stt upload
│       ├── ui/                 # Glasses views (Channel List, Chat View, Voice Confirm, Menu)
│       ├── settings/           # Phone WebView settings form + SDK localStorage sync
│       └── main.ts             # EvenAppBridge lifecycle & background state restore
└── docs/superpowers/specs/
```

In production, `soju` and `soju-evenhub` are intended to sit behind a single HTTPS reverse proxy (e.g., Caddy or nginx) so `/ws` routes to `soju` and `/api/*` routes to `soju-evenhub`. Direct separate URLs are also supported in settings.

---

## 3. Go Companion Service (`companion/`)

### 3.1 Configuration

Configured via environment variables (or CLI flags):

- `LISTEN_ADDR` (default `:8080`)
- `DB_PATH` (default `./soju-evenhub.db`, SQLite)
- `ENCRYPTION_KEY` (32-byte hex/base64 key for encrypting stored `soju` credentials at rest)
- `ALLOWED_ORIGINS` (CORS origins for Plugin WebView requests)
- `STT_API_URL` (OpenAI-compatible `/v1/audio/transcriptions` endpoint, e.g., local `whisper.cpp` server, Groq, or OpenAI)
- `STT_API_KEY` (optional bearer key for cloud STT providers)
- `STT_MODEL` (default `whisper-1`)

### 3.2 Pairing & Authentication (`POST /api/pair`)

- **Request:** JSON `{ "sojuWsUrl", "username", "password", "nick", "pinnedChannels": ["#chan1", "#chan2"], "recipientId": "<optional>" }`.
- **Behavior:**
  1. Validates connectivity and credentials against `sojuWsUrl` using IRCv3 `SASL PLAIN`.
  2. Generates a random `pairToken` (returned to the Plugin and stored in SDK `localStorage`).
  3. Encrypts and persists `{ pairToken, recipientId, sojuWsUrl, username, password, nick, pinnedChannels, lastNotifiedAt, lastNotifiedMsgIds }` in SQLite.
- **Auth on subsequent requests:**
  - `/api/stt`: `Authorization: Bearer <pairToken>`
  - `/api/widget` & `/api/notify`: Resolves user by `X-EvenHub-Recipient-Id` header (sent natively by the Even Realities App) or `token` query parameter / `Authorization` header from widget config.

### 3.3 Dashboard Widget Endpoint (`GET /api/widget`)

- Connects to the user's `soju` instance (with a short in-memory cache of 30 seconds per user to avoid redundant round-trips).
- Negotiates `CAP` (`sasl`, `soju.im/bouncer-networks`, `chathistory`, `server-time`, `message-tags`, `read-marker`).
- Queries networks/buffers, unread counts, and `CHATHISTORY LATEST` (last 5 messages) for `pinnedChannels` (or most active buffers if none pinned).
- Returns display-ready UTF-8 strings strictly bounded to **≤512 UTF-8 bytes** per field:

```json
{
  "header": "IRC · 3 unread",
  "summary": "#even <alice> build is green",
  "channels": "[2*] #even  [1] #ops  #general",
  "latest": "#even <alice> build is green\n#ops <bob> deploy done"
}
```

### 3.4 Push Notifications Endpoint (`POST /api/notify`)

- Polled by the Even Realities App with `X-EvenHub-Recipient-Id`.
- Queries `CHATHISTORY AFTER` since `lastNotifiedAt` across the user's networks/buffers.
- Filters for messages that are either:
  - Direct messages (target equals user's current `nick`), or
  - Channel mentions (message body contains user's `nick`, case-insensitive word boundary, not sent by self).
- Deduplicates using IRCv3 `msgid` (with `(timestamp, sender, target, text)` fallback), updates `lastNotifiedAt` / recent `msgid` ring buffer in SQLite, and returns eligible notification items to the Even Realities App.

### 3.5 Speech-to-Text Endpoint (`POST /api/stt`)

- Accepts `audio/pcm` (`16 kHz`, signed 16-bit LE, mono) or `audio/wav` with a maximum upload size of 5 MB (~2.5 minutes of audio).
- If raw PCM is received, wraps it with a standard 44-byte RIFF/WAVE header in memory.
- Forwards multipart form data (`file`, `model`) to `STT_API_URL` via the Go `Transcriber` interface.
- Returns `{ "text": "<trimmed transcript>" }` (or `{ "text": "" }` when silent/unintelligible).

---

## 4. Even Hub Plugin (`plugin/`)

### 4.1 IRCv3 WebSocket Client (`src/irc/`)

- Connects directly to `soju` over `wss://` using the browser `WebSocket` API (requires `soju` domain in `app.json` network whitelist).
- **Capabilities negotiated:** `sasl`, `soju.im/bouncer-networks`, `draft/chathistory` / `chathistory`, `server-time`, `message-tags`, `echo-message`, `draft/read-marker` / `read-marker`, `labeled-response`.
- **State store:**
  - Tracks networks (`netid`, name, current nick), buffers (`#channel` or DM nick), unread counts, mention flags, and ordered message ring buffers (up to 200 messages per buffer).
  - Loads initial 25 messages via `CHATHISTORY LATEST` when opening a buffer.
  - Loads 25 older messages via `CHATHISTORY BEFORE` when scrolling to top.
  - Sends `MARKREAD` when opening or reading to the bottom of a buffer.
- **Reconnection:** Exponential backoff (1s → 2s → 4s → max 30s) on socket drop, automatically re-fetching missed history via `CHATHISTORY AFTER` on reconnect.

### 4.2 Glasses UI Views (`src/ui/`, 576×288 Canvas)

Uses `@evenrealities/even_hub_sdk` containers and `@evenrealities/pretext` for pixel-accurate line wrapping and scroll sizing.

1. **Channel / DM List View (Default)**
   - **Header (`textObject`, top bar):** Connection state + active nick/network (e.g., `IRC · libera · Connected`).
   - **Buffer List (`listObject`, `isEventCapture: 1`):** Channels and DMs sorted with mentions first, then unreads, then alphabetical (e.g., `[2*] #even`, `[1] alice`, `#general`).
   - **Input:**
     - Scroll up/down: move focus.
     - Single press (`listEvent.CLICK_EVENT`): open **Chat View** for the focused buffer.

2. **Chat View**
   - **Header (`textObject`, top bar):** `#channel` (or DM nick) + status (`Live`, `Loading...`, `REC • Listening...`, `Transcribing...`).
   - **Messages (`textObject`, `isEventCapture: 1`):** Formatted `<nick> text` lines measured with `@evenrealities/pretext`, scrolled to latest on open.
   - **Input:**
     - Scroll up to top (`textEvent.SCROLL_TOP_EVENT`): fetch older `CHATHISTORY BEFORE`.
     - Double press (`sysEvent.DOUBLE_CLICK_EVENT`): return to **Channel / DM List View**.
     - Long press (`sysEvent.LONG_PRESS_EVENT` → `sysEvent.LONG_PRESS_RELEASE_EVENT`): trigger **Hold-to-Speak**.

3. **Hold-to-Speak Flow**
   - On `LONG_PRESS_EVENT`: calls `bridge.audioControl(true, micSource)` (`AudioInputSource.Glasses` by default, or `AudioInputSource.Phone` per settings), clears PCM buffer, updates header to `REC • Listening...`.
   - While held: appends incoming `event.audioEvent.audioPcm` chunks (`Uint8Array`) to the in-memory buffer (hard cap at 60 seconds to prevent runaway uploads).
   - On `LONG_PRESS_RELEASE_EVENT`: calls `bridge.audioControl(false)`, updates header to `Transcribing...`, uploads PCM to `POST /api/stt`.
   - On transcript response:
     - If empty: briefly displays `No speech detected` in header and returns to Chat View.
     - If **Voice Send Mode = Confirm** (default): switches to **Voice Confirm View** showing `Send to #channel:` + transcript text; single press sends `PRIVMSG` and returns to Chat View, double press cancels and returns to Chat View.
     - If **Voice Send Mode = Instant**: immediately sends `PRIVMSG` and briefly displays `Sent` in header.

4. **Contextual Menu** (OS tap-then-long-press menu)
   - `Refresh Channels` — re-syncs buffers from `soju`.
   - `Mark Read` — sends `MARKREAD` for current buffer.
   - `Toggle Mic` — switches between Glasses mic and Phone mic.

### 4.3 Phone Settings Page (`index.html` + `src/settings/`)

Displayed in the phone WebView:
- `soju` WebSocket URL (`wss://...`)
- IRC Username & Password
- Highlight Nick (defaults to IRC username)
- Companion HTTPS Base URL (`https://...`)
- Pinned Widget Channels (comma-separated, e.g. `#even, #ops`)
- Microphone Source (`Glasses` / `Phone`)
- Voice Send Mode (`Preview & confirm` / `Instant send`)
- **Save & Connect** button: persists settings via `bridge.setLocalStorage`, calls `POST /api/pair` on the companion, and connects/reconnects the IRCv3 WebSocket.

### 4.4 Background Lifecycle

- Uses `setBackgroundState` / `onBackgroundRestore` to persist the active view and selected `(network, buffer)` across phone background/foreground transitions.
- Restores the active glasses page and catches up missed messages via `CHATHISTORY AFTER` when returning to foreground.

---

## 5. Dashboard Widget (`plugin/public/widget/`)

### 5.1 Layout (`layout.json`)

- **`card` (352×288):** 2 text containers (`containerTotalNum: 2`):
  - `header` (ID 1): `x: 16, y: 12, w: 320, h: 36`
  - `summary` (ID 2): `x: 16, y: 56, w: 320, h: 216`
- **`expanded` (576×288):** 3 text containers (`containerTotalNum: 3`):
  - `header` (ID 1): `x: 24, y: 12, w: 528, h: 36`
  - `channels` (ID 2): `x: 24, y: 56, w: 528, h: 48`
  - `latest` (ID 3): `x: 24, y: 112, w: 528, h: 164`

### 5.2 Manifest & Previews (`manifest.json`, `fixture.json`, `icon.png`)

- `data.interval`: `60` (integer seconds, minimum permitted by `evenhub` CLI 0.3.1).
- `data.endpoint`: Companion `GET /api/widget`.
- `responseMap`: Maps `header`, `summary`, `channels`, `latest` from JSON root fields.
- `notify`: Declares `endpoint` pointing to companion `POST /api/notify`.
- `defaultData`: Concise placeholder values strictly ≤32 UTF-8 bytes per container (e.g., `"IRC"`, `"Open plugin to pair"`, `""`, `""`).
- `fixture.json`: Realistic sample data for the Even Realities App "Add Widget" preview card.
- `icon.png`: 24×24 monochrome status icon.

### 5.3 App Permissions (`app.json`)

- `min_sdk_version`: `"0.0.16"`
- Permissions: `g2-microphone`, `phone-microphone`
- Network whitelist: User's `soju` and companion HTTPS/WSS domains.

---

## 6. Error Handling

- **Invalid `soju` credentials or unreachable server:** Phone settings page displays the exact connection error; glasses display `Disconnected · Check phone settings`.
- **WebSocket drop mid-chat:** Header switches to `Reconnecting...`; messages queued or typed after drop fail fast with a visible error rather than silently dropping.
- **STT failure / timeout (15s):** Header briefly shows `STT error` and returns cleanly to Chat View; mic is guaranteed to be stopped in a `finally` block (`bridge.audioControl(false)`).
- **Empty or short audio (<300ms):** Skips `/api/stt` call and shows `Hold longer to speak` to avoid accidental taps.
- **Widget refresh failure:** Handled natively by the Even Realities App, which retains the last successful Widget render.

---

## 7. Testing Strategy

### 7.1 Go Companion (`companion/`)

- **`go test ./...`** with an in-process mock IRCv3 WebSocket server and mock HTTP `/v1/audio/transcriptions` server:
  - `store`: credential encryption/decryption round-trip, recipient/token lookup, notification cursor persistence.
  - `ircclient`: `CAP`/`SASL`/`soju.im/bouncer-networks`/`CHATHISTORY` parsing and error handling.
  - `widget`: UTF-8 byte-budget truncation (≤512 bytes) without splitting multibyte UTF-8 characters.
  - `notify`: mention & DM matching, self-message exclusion, `msgid` deduplication.
  - `stt`: PCM→WAV header validity, size-limit enforcement, upstream STT error propagation.

### 7.2 Even Hub Plugin (`plugin/`)

- **Vitest unit tests:**
  - IRCv3 line/tag/prefix parser, `CAP` & `SASL` state machine, `CHATHISTORY` batch assembly, `MARKREAD` tracking.
  - Voice state machine (`idle` → `recording` → `transcribing` → `confirming` / `idle`), including `Confirm` vs `Instant` send modes and error recovery.
  - `@evenrealities/pretext` wrapping/truncation for 576×288 containers.
- **Simulator verification (`evenhub-simulator`):**
  - Run the Vite dev server in `evenhub-simulator`, verify Channel List navigation, Chat View scrolling, and automated `LONG_PRESS_EVENT` / `LONG_PRESS_RELEASE_EVENT` hold-to-speak flow against a local mock `soju` + companion.
- **Packaging validation:**
  - `evenhub pack` validation of `app.json` and `dist/widget/*` (layout limits, `defaultData` ≤32 bytes, `interval >= 60`).
