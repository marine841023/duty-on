# Contributing to Duty On · 开工啦

Thanks for your interest! Issues and pull requests are welcome.
感谢关注！欢迎提 Issue 和 PR（中英文都可以）。

## Ways to contribute

- **Bug reports** — use the bug report template; include your OS, app version,
  and steps to reproduce
- **Feature ideas** — open a feature request first so we can align on scope
- **New IDE integrations** — the hook protocol is a plain HTTP POST to
  `127.0.0.1:17521/hook`; see `hooks/hooks-template.json` and
  `device/src/backend/state_manager.cpp` for the event model
- **Translations** — `device/src/ui/i18n.cpp` holds all locales; keep key
  order aligned
- **Live2D models** — we can only bundle models with a redistribution-friendly
  license; user models can always be dropped into `~/.dutyon/live2d/` locally

## Development setup

2.0 is a single-process C++ application (embedded HTTP server + state machine
+ native Live2D client). Install the VS 2022 x64 C++ tools, Windows SDK, CMake 3.21+, and Git.
Before configuring, prepare Cubism 5-r.5, GLEW 2.2.0, and cpp-httplib v0.18.7
as described in [device/README.md](device/README.md). Run from the repository root:

```powershell
cmake -S device -B device/build -G "Visual Studio 17 2022" -A x64
cmake --build device/build --config Release --parallel 4
.\device\build\Release\dutyon-pet.exe
```

The standalone C++ tests need no graphics SDK. They use nlohmann/json 3.11.3
from `device/third_party/deps/json-3.11.3/include/` if present, otherwise CMake
fetches the pinned revision. For offline builds, pass `-DJSON_INCLUDE_DIR=...`
pointing to the directory containing `nlohmann/json.hpp`.

The application build needs no npm. Hook bridge regression tests use Node.js
and Windows PowerShell. From the repository root:

```powershell
cmake -S device/tests -B device/build/backend-tests -G "Visual Studio 17 2022" -A x64
cmake --build device/build/backend-tests --config Release
ctest --test-dir device/build/backend-tests -C Release --output-on-failure
node hooks/tests/bridge.test.cjs
```

See [Hook review](docs/hook-review.md) for protocol details and limitations.
Package a Release build with `powershell -File tools/build-package.ps1`;
install NSIS locally first. Packages default to `tools/dist/`. To avoid overwriting a release, use a fresh `-Dist` directory and verify it with `tools/verify-releases.ps1 -Dist <dir> -LocalOnly`. See the [system validation matrix](docs/refactor-validation.md) for additional regression commands and scope.

## Conventions

- **C++**: state transitions belong in `device/src/backend/state_manager.cpp`;
  platform window/click-through logic in `device/src/platform/`, IDE window
  scanning in `device/src/backend/ide_scanner.cpp`
- **Commits**: concise imperative messages, Chinese or English both fine
  (e.g. `fix: 迷你模式切换后模型缩放错乱` / `feat: add /live2d file route`)
- Don't commit `device/build/`, `device/third_party/` (Cubism SDK license
  forbids redistribution), or anything under `~/.dutyon/` (user data)

## Pull requests

1. Fork & branch from the target branch (`master` for 1.x, `v2.0-dev` for 2.0)
2. `cmake --build` green on your platform
3. Describe the user-visible behavior change and how you verified it
