# even-irc (`soju-evenhub`)

An [Even Realities G2](https://hub.evenrealities.com/) smart glasses IRC client built for [`soju`](https://codeberg.org/emersion/soju) (alongside web clients like [`gamja`](https://codeberg.org/emersion/gamja)).

Includes:
- **Interactive Glasses Plugin (`plugin/`)** — Direct IRCv3 WebSocket chat to an unmodified `soju` bouncer, channel & DM switching, `CHATHISTORY` scrollback, `MARKREAD`, contextual menu, and **hold-to-speak** voice replies (with configurable Preview & Confirm or Instant Send).
- **Dashboard Widget & Push Notifications (`plugin/public/widget/` + `companion/`)** — Glanceable G2 Dashboard `Card` (352×288) and `Expanded` (576×288) views plus push notifications for IRC mentions and DMs.
- **Standalone Go Companion (`companion/`)** — Lightweight Go binary (`soju-evenhub`) that keeps `soju` untouched while serving `/api/pair`, `/api/widget`, `/api/notify`, and `/api/stt` (16 kHz mono PCM → WAV → OpenAI-compatible Whisper API).

---

## Architecture

```text
Even G2 Glasses ◄──BLE──► Even Realities App (Phone)
                            ├── WebView (Plugin) ──WSS (IRCv3)──────────────► soju (unmodified)
                            │                    └──HTTPS (/api/pair, /stt)─► soju-evenhub (Go)
                            └── Native Scheduler ──HTTPS (/api/widget, /notify)──► soju-evenhub ──WS──► soju
```

---

## Features

- **Unmodified `soju`:** Plugin connects directly to `soju`'s WebSocket listener (`text.ircv3.net`) using `CAP LS 302`, `SASL PLAIN`, `draft/chathistory` / `chathistory`, `server-time`, `message-tags`, `echo-message`, and `draft/read-marker` / `read-marker`.
- **Dashboard Widget:** Shows total unread count, pinned channel badges (`[2*] #even`), and latest messages on the G2 Dashboard (`60s` refresh interval).
- **Mention & DM Notifications:** Polls `soju` for new highlights and direct messages, deduplicated by IRCv3 `msgid` with persistent SQLite cursors.
- **Hold-to-Speak:** Hold the G2 temple or R1 ring in Chat View to capture 16 kHz signed 16-bit LE mono PCM audio (glasses mic or phone mic), transcribe via any OpenAI-compatible `/v1/audio/transcriptions` server (local `whisper.cpp`, Groq, or OpenAI), and either preview/confirm on the glasses or send immediately.
- **Encrypted Credential Storage:** Pairing tokens and `soju` credentials are encrypted at rest in SQLite using AES-256-GCM.

---

## Glasses Controls (Even G2 / R1 Ring)

| View | Gesture | Action |
|---|---|---|
| **Channel / DM List** | Swipe up / down | Scroll buffers (mentions first, then unreads) |
| **Channel / DM List** | Single press | Open selected channel or DM |
| **Chat View** | Swipe up (at top) | Load older `CHATHISTORY` |
| **Chat View** | Hold → Release | Hold-to-speak voice reply (≥ 300ms, max 60s) |
| **Chat View** | Double press | Return to Channel / DM List |
| **Voice Confirm** | Single press | Send transcribed message (`PRIVMSG`) |
| **Voice Confirm** | Double press | Cancel and return to Chat View |
| **Any View** | Tap + Long press | OS Contextual Menu (`Refresh Channels`, `Mark Read`, `Toggle Mic`) |

---

## Quick Start

### Prerequisites

- **Go** `1.25+`
- **Node.js** `20+` & `npm`
- **Even Hub CLI & Simulator:**
  ```bash
  npm install -g @evenrealities/evenhub-cli @evenrealities/evenhub-simulator
  ```
- A running **`soju`** instance with a WebSocket listener enabled (e.g. `listen ws://127.0.0.1:8081` behind HTTPS)
- An OpenAI-compatible **Whisper / STT** server (e.g. local `whisper.cpp` server, Groq, or OpenAI)

### 1. Run the Go Companion (`companion/`)

Copy [companion/.env.example](companion/.env.example) and set your environment variables:

```bash
cd companion
export LISTEN_ADDR=":8080"
export DB_PATH="./soju-evenhub.db"
export ENCRYPTION_KEY="$(openssl rand -hex 32)"
export ALLOWED_ORIGINS="*"
export STT_API_URL="http://127.0.0.1:8082/v1/audio/transcriptions"
export STT_API_KEY="" # optional for local whisper.cpp
export STT_MODEL="whisper-1"

go run ./cmd/soju-evenhub
```

#### Reverse Proxy Example (Caddy)

Hosting `soju` and `soju-evenhub` behind the same HTTPS domain keeps configuration and CORS simple:

```caddyfile
irc.example.com {
    handle /ws* {
        reverse_proxy 127.0.0.1:8081
    }
    handle /api/* {
        reverse_proxy 127.0.0.1:8080
    }
    handle {
        # Optional: serve gamja web client
        reverse_proxy 127.0.0.1:8083
    }
}
```

### 2. Run the Plugin Locally (Simulator or QR Sideload)

```bash
cd plugin
npm install
npm run dev
```

Preview in the desktop simulator:
```bash
evenhub-simulator http://localhost:5173
```

Or sideload onto physical G2 glasses via QR code:
```bash
evenhub qr --url http://<your-lan-ip>:5173
```

Open the phone WebView settings page, fill in your `soju` WebSocket URL, IRC credentials, Companion HTTPS URL, pinned widget channels, mic source, and voice send mode, then tap **Save & Connect**.

### 3. Build & Package `.ehpk`

Before packaging for deployment, update the `endpoint` / `url` fields in [plugin/public/widget/manifest.json](plugin/public/widget/manifest.json) from `https://irc.example.com` to your companion's HTTPS domain (and tighten `permissions.network` in [plugin/app.json](plugin/app.json) if desired).

```bash
cd plugin
npm run build
evenhub pack app.json dist -o soju-irc.ehpk
```

---

## Development & Testing

```bash
# Go companion (unit, race, vet, build)
cd companion
go test -count=1 -race -v ./...
go vet ./...
go build ./cmd/soju-evenhub

# Even Hub Plugin & Widget (Vitest + TypeScript + Vite build)
cd ../plugin
npm test
npm run build
```

---

## Project Layout

```text
├── companion/                  # Standalone Go companion service (soju-evenhub)
│   ├── cmd/soju-evenhub/       # Entrypoint & env config
│   └── internal/
│       ├── store/              # AES-256-GCM encrypted SQLite pairing & cursor store
│       ├── ircclient/          # IRCv3 WebSocket client for soju
│       ├── widget/             # Dashboard Widget payload builder (≤512 UTF-8 bytes/field)
│       ├── notify/             # Mention/DM detection & msgid deduplication
│       ├── stt/                # 16 kHz mono PCM → WAV encoder & OpenAI-compatible STT
│       └── httpapi/            # HTTP API (/api/pair, /api/widget, /api/notify, /api/stt)
├── plugin/                     # Even Hub G2 App (Vite + TypeScript)
│   ├── app.json                # Even Hub manifest (min_sdk_version 0.0.16)
│   ├── index.html              # Phone WebView settings UI
│   ├── public/widget/          # Dashboard Widget bundle (layout, manifest, fixture, icon)
│   └── src/
│       ├── irc/                # Direct soju IRCv3 WebSocket client & buffer store
│       ├── audio/              # PCM capture buffer & hold-to-speak VoiceController
│       ├── ui/                 # 576×288 GlassesUIController & message formatting
│       ├── settings/           # SDK localStorage persistence & /api/pair client
│       └── main.ts             # EvenAppBridge bootstrap
└── docs/superpowers/           # Design spec & implementation plan
```

## License

MIT — see [LICENSE](LICENSE).
