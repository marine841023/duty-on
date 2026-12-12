<div align="center">

<img src="docs/assets/hero.png" alt="Duty On" width="720"/>

# Duty On · 开工啦 — AI Task Pet + Desk Companion Screen

**Your favorite character watches your AI agents, so you don't have to.**

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20ARM%20Linux%20(device)-blue)]()
[![Built with C++](https://img.shields.io/badge/C%2B%2B17-native%20%7C%20no%20WebView-00599C?logo=cplusplus&logoColor=white)]()
[![Release](https://img.shields.io/github/v/release/marine841023/duty-on)](https://github.com/marine841023/duty-on/releases)

**English** · [简体中文](README.zh-CN.md)

[Official Downloads & Cloud](https://dutyon.megrezsoft.com/#download) · [GitHub Releases](https://github.com/marine841023/duty-on/releases/latest) · [Gitee Releases](https://gitee.com/megrezsoft/duty-on/releases) · [v2.0.28 Notes](docs/release-notes/v2.0.28.md)

</div>

---

## What is Duty On?

Running AI coding agents across several IDEs and CLIs at once? Stop Alt-Tabbing to check whether they are still running, done, or blocked waiting for your approval.

**Duty On** receives native lifecycle hook events from **Trae / Qoder / Cursor / Codex / OpenCode / Claude Code / Google Antigravity** and distills every active session into one live character:

- 💤 **Sleeping** — all sessions are idle; she naps with floating Zzz
- ⚡ **Working** — an AI turn or tool call is actively running
- 🔔 **Alert** — an agent needs your permission or input (with configurable audio alerts, capped at two reminder rounds to stay unobtrusive)
- ✅ **Completed** — briefly highlights a finished turn with a green lamp and chime

**One C++17 codebase, two form factors:**

| | 🖥 Windows Desktop | 📟 ARM Linux Companion Screen |
|---|---|---|
| Form | Transparent floating Live2D / GIF pet + USB/extended secondary display | Standalone desk screen (480×800 portrait / 800×480 landscape) |
| Rendering | GLFW + OpenGL + Dear ImGui (no WebView) | DRM/GBM + GLES3 direct rendering (no X11) |
| Footprint | Single `dutyon-pet.exe` (~116 MB working set with Live2D) | Single ~14 MB binary |
| Sync | Embedded local HTTP backend | Wi-Fi polling of PC `/api/status` + automatic model/audio sync |
| Extras | Project status bar, system monitor, per-app audio output, mini mode | Duty tiles task list, themed clock, captive-portal Wi-Fi setup, photo frame |

---

## Download & Quick Start

### Current Release: **v2.0.28** ([Release Notes](docs/release-notes/v2.0.28.md))

| Platform | Download |
|---|---|
| 🖥 Windows 10/11 x64 | [Installer](https://dutyon.megrezsoft.com/api/app/artifact?kind=installer&sha256=88ebf5529d9262e2ccceb9df9446e16b08b3f838d4db9e362e1ca75f7b7cfcb9) · [Installer ZIP (recommended)](https://dutyon.megrezsoft.com/api/app/artifact?kind=bundle&sha256=152d1feeb1e8ac13973ccbf144f42cf4cca03fc86906ccfc5379ed42d360404b) |
| 🔄 Existing Users | Right-click the pet → **Cloud Account → Check for Updates** for one-click OTA |
| 📟 Hardware Device | Build from [`device/`](device/) via Windows cross-compilation (see below) |

> Upgrading preserves your `~/.dutyon/` settings, custom GIF characters, and Live2D models.

---

## Supported AI Tools (7 Integrations)

On startup, Duty On automatically detects installed tool directories and idempotently merges its own hook entries while leaving your existing settings and hooks untouched. You can also refresh or inspect status anytime via right-click → **Install IDE Integration** / **IDE Integration Status**.

| Tool | Badge | Hook Config Path | Notes |
|---|---|---|---|
| **Trae / TraeCode CN** | `T` | `~/.trae-cn/hooks.json` | Native window title & multi-root workspace parsing; enable Hooks in Trae settings |
| **Qoder / Qoder CN** | `Q` | `~/.qoder/settings.json`, `~/.qoder-cn/settings.json` | 12 lifecycle events including subagents, tool failures, permissions, and workspace-less chats |
| **Cursor** | `C` | `~/.cursor/hooks.json` | Flat schema, 10 normalized events with compliant observer responses |
| **Codex CLI** | `X` | `$CODEX_HOME/hooks.json` (default `~/.codex/hooks.json`) | 14 events; review and trust updated entries in Codex `/hooks` |
| **OpenCode** | `O` | `~/.config/opencode/plugins/dutyon-bridge.js` | Server event-bus JS plugin with parent/child session and permission/question tracking |
| **Claude Code** | `A` | `$CLAUDE_CONFIG_DIR/settings.json` (default `~/.claude/settings.json`) | Covers CLI, desktop app, and IDE extensions (14 events); Esc interrupts fall back to idle notification |
| **Google Antigravity** | `G` | `~/.gemini/config/hooks.json` | Covers App, CLI, IDE, and IDE extensions via dedicated `"dutyon"` hook; supports `ask_question` alerts, tool failures, and cancel/error stops |

See [Hook Review](docs/hook-review.md) for protocol details, edge cases, and troubleshooting.

---

## Highlights

### 🖥 Desktop Pet & Audio

- **Live2D & Custom GIF Characters** — 5 built-in Cubism 4 models; drop any Cubism 4 model into `~/.dutyon/live2d/`, or build custom characters from **GIF / PNG / JPG / WebP / MP4 / WebM** with per-state animations and sounds.
- **True Click-Through & Status Bar** — interactive only over the character and menus; per-project status bar with tool badges and click-to-focus window switching; 130×210 mini mode, 2× Hi-DPI, 8 languages, login autostart, and system tray controls.
- **Independent Audio Output** — choose a dedicated Windows playback device and independent volume (0%–100%) for Duty On notifications without changing system volume.

### 📺 Secondary Display Modes (TURZX 5.2" & Extended Screens)

| Mode | Best for | Setup |
|---|---|---|
| **Direct USB** | Driving a compatible TURZX screen directly without extending the Windows desktop | Set **Normal Mode** in vendor tool → Duty On **Device → Secondary Display → Display Mode → Direct USB** (fixed 720×1280 output) |
| **Windows Secondary Display** | Full-screen pet on an extended display with optional side-by-side PC metrics on ultrawides | Set **Desktop Mode** + vendor driver → extend display in Windows → enable Windows Secondary Display + Dedicated TURZX Screen in Duty On |

Dedicated Windows displays support **Block Mouse Entry** (hold **Ctrl + Alt** to enter temporarily) and auto/left/right layouts. See [Secondary Display Layout](docs/secondary-display-layout.md) and [TURZX Guide](docs/turzx-display.md).

### 📟 Hardware Companion Screen (ARM Linux)

Pair a low-cost ARM board (reference: Orange Pi Zero 2W + Debian 13 + HDMI display) for an always-on desk status screen:

- Live2D stage with animated status lamps, duty-tile task list, and themed clock.
- Keyboard-free Wi-Fi provisioning via `DutyOn-XXXX` hotspot + captive portal, 6-digit PC pairing code, automatic character/audio sync, HDMI sound alerts, and automatic photo-frame mode when offline. See [Device Review](docs/device-review.md).

### ☁️ Cloud Space & Character Studio

The official cloud service is live at [dutyon.megrezsoft.com](https://dutyon.megrezsoft.com) (self-hostable via Docker; see [server/README.md](server/README.md)):

- **Two-Way Sync** — versioned (`rev` / `If-Match`) config reconciliation, animation/model/audio sync, `cloud-trash` safety net for deletions, and in-use reference protection.
- **Character Generation Studio** — 5-step web workflow (profile → base image → 3 state animations → voice & lines → review & publish) with multi-reference or first/last-frame video generation, chroma-key transparent GIF export, voice cloning, and encrypted provider management.

---

## Architecture

```text
┌────────────────────────────────────────────────────────────────┐
│  dutyon-pet.exe (single native C++17 process, desktop + device)│
│  ┌──────────────────────────────┬────────────────────────────┐ │
│  │ Desktop: GLFW + OpenGL + ImGui│ Device: DRM/GBM GLES3     │ │
│  │ Live2D / GIF · 2nd screen    │ Stage · Duty tiles · Clock │ │
│  ├──────────────────────────────┴────────────────────────────┤ │
│  │ Embedded backend: state machine · HTTP · scanner · hooks  │ │
│  └───────────────┬────────────────────────────┬──────────────┘ │
└──────────────────┼────────────────────────────┼────────────────┘
                   │ POST /hook (127.0.0.1)     │ /api/status (Wi-Fi)
  ┌────┬─────┬─────┴┬─────┬────┬──────┬───┐     ┌──────────────┐
  │Trae│Qoder│Cursor│Codex│ OC │Claude│AGY│     │ 📟 Device    │
  └────┴─────┴──────┴─────┴────┴──────┴───┘     └──────────────┘
```

| Canonical Event | Meaning | Session Status |
|---|---|---|
| `SessionStart` | Session created | Online (`idle`) |
| `UserPromptSubmit` / `PreModelRequest` | User message / new model turn | `thinking` (working) |
| `PreToolUse` / `PostToolUse` / `PostToolUseFailure` | Tool start / finish / failure | `tool-use` ↔ `thinking` |
| `Notification` / `PermissionRequest` / ask-user tools (`ask_question`, etc.) | Waiting for user approval or answer | `confirmation-needed` (🔔 alert) |
| `PermissionResolved` | Permission / question answered | Clears only matching request |
| `Stop` | Agent turn finished | Once all child agents finish → `completed` (30s) → `idle` |
| `Interrupt` / `StopFailure` | Canceled or errored turn | `idle` (no completion chime) |
| `SessionEnd` | Session closed | Remove session |

Aggregate priority: `alert` > `working` > `sleeping`.

---

## Build from Source

### Desktop (Windows)

Use Visual Studio 2022 with x64 C++ tools, Windows SDK, CMake (3.21+ for this generator), and Git. After cloning and before configuring, install Cubism Native SDK 5-r.5, GLEW 2.2.0 (Windows binaries), and the cpp-httplib v0.18.7 header as shown in [device/README.md](device/README.md). CMake fetches the other desktop dependencies at pinned commits unless you provide local sources.

```powershell
git clone -b v2.0-dev https://github.com/marine841023/duty-on.git
cd duty-on
cmake -S device -B device/build -G "Visual Studio 17 2022" -A x64
cmake --build device/build --config Release --parallel 4

# Build NSIS installer, distribution ZIP, and OTA update ZIP into tools/dist/
powershell -File tools/build-package.ps1
```

### Hardware Device (ARM64 Cross-Compile)

```bash
# Requires tools/cross/ (Arm GNU 13.2) and device/sysroot/
cmake -G Ninja -S device -B device/build-cross \
  -DCMAKE_TOOLCHAIN_FILE=cmake/aarch64-toolchain.cmake \
  -DCMAKE_BUILD_TYPE=Release -DCPR_ENABLE_SSL=OFF
cmake --build device/build-cross -j
powershell .userdata/deploy-cross.ps1
```

### Tests

```powershell
# From the repository root; no Cubism SDK or GLEW needed.
# C++ backend & hooks installer tests
cmake -S device/tests -B device/build/backend-tests -G "Visual Studio 17 2022" -A x64
cmake --build device/build/backend-tests --config Release --parallel 4
ctest --test-dir device/build/backend-tests -C Release --output-on-failure

# Hook bridge tests
node hooks/tests/bridge.test.cjs
node hooks/tests/opencode.test.cjs

# Cloud server Go tests
cd server; go test ./...
```

[Extended regression coverage](docs/refactor-validation.md)

---

## Measured Memory Footprint

| Version | Processes | Working Set (sum) | Private Memory (sum) |
|---|---|---|---|
| 1.x (WebView2) | `duty-on.exe` + 6 WebView2 processes | ~465 MB | ~195 MB |
| **2.0 (native C++17)** | **single `dutyon-pet.exe`, nothing hidden** | **~116 MB** | **~114 MB** |

---

## Contributing & License

- Issues and PRs are welcome — see [CONTRIBUTING.md](CONTRIBUTING.md).
- Source code: [MIT](LICENSE). Bundled Live2D runtime and sample models are © Live2D Inc. and used under their respective licenses — see [NOTICE](NOTICE).
