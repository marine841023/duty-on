<div align="center">

<img src="docs/assets/hero.png" alt="Duty On" width="720"/>

# 开工啦 (Duty On) · AI 任务桌宠 + 桌面陪伴屏

**让喜欢的角色替你盯梢——AI 在忙什么，一眼就知道。**

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20ARM%20Linux%20(device)-blue)]()
[![Built with C++](https://img.shields.io/badge/C%2B%2B17-native%20%7C%20no%20WebView-00599C?logo=cplusplus&logoColor=white)]()
[![Release](https://img.shields.io/github/v/release/marine841023/duty-on)](https://github.com/marine841023/duty-on/releases)

[English](README.md) · **简体中文**

[官网下载与云空间](https://dutyon.megrezsoft.com/#download) · [GitHub Releases](https://github.com/marine841023/duty-on/releases/latest) · [Gitee Releases](https://gitee.com/megrezsoft/duty-on/releases) · [v2.0.28 更新说明](docs/release-notes/v2.0.28.md)

</div>

---

## 它是什么？

同时开着好几个 AI 编程工具跑任务，还要不停 Alt-Tab 检查它们是在干活、干完了、还是卡在等你确认？

**开工啦 (Duty On)** 通过原生 Hook 事件实时聚合 **Trae / Qoder / Cursor / Codex / OpenCode / Claude Code / Google Antigravity** 七种工具的会话状态，浓缩为一个桌面角色的即时演出：

- 💤 **睡觉**：所有会话空闲时，角色闭眼休息，飘出 ZZZ
- ⚡ **忙碌**：有 AI 思考或工具执行时，角色进入专注工作状态
- 🔔 **提醒**：需要你授权或回答问题时，角色高亮提醒并播放提示音（默认最多两轮提醒后自动静默，避免打扰）
- ✅ **已完成**：主回合刚完成时短暂亮起绿色完成态并播放完成音

**一套 C++17 核心代码，同时驱动桌面端与硬件陪伴屏：**

| | 🖥 Windows 桌面端 | 📟 ARM Linux 硬件陪伴屏 |
|---|---|---|
| 形态 | 透明悬浮 Live2D / GIF 桌宠，支持 USB/扩展副屏 | 独立桌面小屏（480×800 竖屏 / 800×480 横屏） |
| 渲染 | GLFW + OpenGL + Dear ImGui（无 WebView） | DRM/GBM + GLES3 直渲（无 X11） |
| 进程与内存 | 单进程 `dutyon-pet.exe`，挂 Live2D 实测 ~116 MB | 单可执行文件 ~14 MB |
| 数据联动 | 内嵌 HTTP 后端直连 | Wi-Fi 轮询 PC `/api/status`，自动同步模型与声音 |
| 扩展能力 | 项目状态栏、系统监控、独立音频输出、迷你模式 | 值班牌任务清单、主题时钟、Wi-Fi 配网、电子相框 |

---

## 下载与快速开始

### 当前版本：**v2.0.28**（[查看更新说明](docs/release-notes/v2.0.28.md)）

| 平台 | 获取方式 |
|---|---|
| 🖥 Windows 10/11 x64 安装器 | [官方直链](https://dutyon.megrezsoft.com/api/app/artifact?kind=installer&sha256=88ebf5529d9262e2ccceb9df9446e16b08b3f838d4db9e362e1ca75f7b7cfcb9) · [分发 ZIP（推荐）](https://dutyon.megrezsoft.com/api/app/artifact?kind=bundle&sha256=152d1feeb1e8ac13973ccbf144f42cf4cca03fc86906ccfc5379ed42d360404b) |
| 🔄 已安装用户 | 右键角色 → **云端账户 → 检查更新**，一键 OTA 升级 |
| 📟 硬件设备端源码 | [`device/` 目录](device/)（Windows 宿主交叉编译，见下文） |

> 升级保留所有配置：各版本共用 `~/.dutyon/` 配置、自定义 GIF 角色与 Live2D 模型。

---

## 支持的 7 种 AI 工具

桌宠启动时会自动检测已安装的工具目录并幂等合并 Hook（只维护 DutyOn 自己的条目，保留你的全部其他配置与 Hook）。如需手动刷新，右键角色 → **安装 IDE 集成**，通过 **IDE 集成状态** 可逐项查看接入情况。

| 工具 | 徽章 | 配置路径 | 说明 |
|---|---|---|---|
| **Trae / TraeCode CN** | `T` | `~/.trae-cn/hooks.json` | 完整窗口标题与多根工作区识别，需在 Trae 设置中开启 Hooks |
| **Qoder / Qoder CN** | `Q` | `~/.qoder/settings.json`、`~/.qoder-cn/settings.json` | 12 类事件，支持子代理、工具失败、权限与无工作区对话 |
| **Cursor** | `C` | `~/.cursor/hooks.json` | Flat 格式，支持 10 类生命周期事件与观察者合法回执 |
| **Codex CLI** | `X` | `$CODEX_HOME/hooks.json`（默认 `~/.codex/hooks.json`） | 14 类事件，安装或更新后需在 Codex `/hooks` 中确认信任 |
| **OpenCode** | `O` | `~/.config/opencode/plugins/dutyon-bridge.js` | 事件总线 JS 插件，支持父子会话与权限/提问精确消除 |
| **Claude Code** | `A` | `$CLAUDE_CONFIG_DIR/settings.json`（默认 `~/.claude/settings.json`） | 覆盖 CLI / 桌面 / IDE 扩展，14 类事件；Esc 中断由约一分钟后空闲通知兜底 |
| **Google Antigravity** | `G` | `~/.gemini/config/hooks.json` | 覆盖 App / CLI / IDE 扩展，维护独立 `"dutyon"` 具名条目，支持 `ask_question` 提醒、工具失败及用户取消/错误终止 |

详细事件协议、边界与排查见 [Hook Review](docs/hook-review.md)。

---

## 核心特性

### 🖥 桌面端与音频控制

- **Live2D 与自定义 GIF 角色**：内置 5 个 Cubism 4 模型，将任意模型放入 `~/.dutyon/live2d/` 即可切换；支持导入任意 **GIF / PNG / JPG / WebP / MP4 / WebM** 为三种状态分别绑定动画与声音。
- **智能点击穿透与状态栏**：仅在角色与菜单区域响应交互，其余点击直达下层窗口；底部状态栏展示每个项目的实时状态与来源徽章，点击跳转对应窗口；支持 130×210 迷你模式、2× Hi-DPI、8 种语言、开机自启与托盘控制。
- **独立提示音输出**：在「声音管理」中单独指定 Windows 音频输出设备与音量（0%–100%），不影响系统主音量；无线陪伴屏在线时自动切回系统默认输出，离线后恢复。

### 📺 专属副屏支持（TURZX 5.2 寸等）

| 模式 | 适用场景 | 配置步骤 |
|---|---|---|
| **直连模式（USB）** | 让兼容的 TURZX 屏只显示桌宠，不占用 Windows 扩展桌面 | 图灵官方工具选「普通模式」→ Duty On「设备 → 副屏设备 → 副屏模式 → 直连模式（USB）」（固定 720×1280 输出） |
| **Windows 副屏模式** | 扩展屏全屏展示桌宠，或在超宽屏并排显示系统监控 | 官方工具选「桌面模式」并安装驱动 → Windows 启用扩展显示 → Duty On 开启「Windows 副屏模式」与「TURZX 桌宠专属屏」 |

Windows 专属副屏支持「禁止鼠标进入」（按住 **Ctrl + Alt** 临时进入）与自动/靠左/靠右布局。详见 [副屏布局指南](docs/secondary-display-layout.md) 和 [TURZX 接入说明](docs/turzx-display.md)。

### 📟 硬件陪伴屏（ARM Linux）

使用一块低成本 ARM 开发板（参考硬件：Orange Pi Zero 2W + Debian 13 + HDMI 小屏）即可组装桌面 AI 陪伴屏：

- **Live2D 舞台与值班牌**：实时演出全机 AI 会话状态、带动画状态灯的任务清单与主题色时钟。
- **无键盘配网与配对**：无可用网络时自动开启热点 `DutyOn-XXXX`（附屏幕密码与 Captive Portal 配网页）；屏幕展示 6 位配对码，PC 端右键「设备 → 无线设备 → 配对设备」输入即连，模型与音频自动同步。
- **电子相框与语音**：未连接 PC 时自动切入相框轮播；支持 HDMI 提示音与语音交互模式。详见 [设备端稳定审查](docs/device-review.md)。

### ☁️ 云空间与角色创作台

官方服务运行于 [dutyon.megrezsoft.com](https://dutyon.megrezsoft.com)（支持自建部署，见 [服务端文档](server/README.md)）：

- **双向云同步**：配置带版本号（`rev` / `If-Match`）防冲突覆盖，动画/模型/声音双向同步，本机误删进 `cloud-trash` 回收站，正在使用的资源受引用保护。
- **角色创作台**：网页端提供五步创作流程（角色资料 → 角色形象 → 三种动画 → 声音与台词 → 检查并发布），支持多图参考 / 首尾帧、绿蓝幕边缘采样抠图、复用原视频重导出与音色克隆配音，发布后桌宠一分钟内自动同步。

---

## 工作原理

```text
┌────────────────────────────────────────────────────────────────┐
│  dutyon-pet.exe (单个原生 C++17 进程，桌面与设备共用核心)       │
│  ┌──────────────────────────────┬────────────────────────────┐ │
│  │ 桌面端: GLFW + OpenGL + ImGui│ 硬件端: DRM/GBM GLES3 直渲 │ │
│  │ Live2D / GIF · 副屏 · 音频   │ 舞台光 · 值班牌 · 时钟     │ │
│  ├──────────────────────────────┴────────────────────────────┤ │
│  │ 内嵌后端: 状态机 · HTTP Server · 窗口扫描 · Hook 安装     │ │
│  └───────────────┬────────────────────────────┬──────────────┘ │
└──────────────────┼────────────────────────────┼────────────────┘
                   │ POST /hook (127.0.0.1)     │ /api/status (Wi-Fi)
  ┌────┬─────┬─────┴┬─────┬────┬──────┬───┐     ┌──────────────┐
  │Trae│Qoder│Cursor│Codex│ OC │Claude│AGY│     │ 📟 硬件陪伴屏 │
  └────┴─────┴──────┴─────┴────┴──────┴───┘     └──────────────┘
```

| 规范事件 | 含义 | 会话状态 |
|---|---|---|
| `SessionStart` | 会话创建 | 项目上线 (`idle`) |
| `UserPromptSubmit` / `PreModelRequest` | 用户发消息 / 新回合开始 | `thinking`（忙碌） |
| `PreToolUse` / `PostToolUse` / `PostToolUseFailure` | 工具执行前/后/失败 | `tool-use` ↔ `thinking` |
| `Notification` / `PermissionRequest` / `ask_question` 等提问工具 | 等待用户授权或作答 | `confirmation-needed`（🔔 提醒） |
| `PermissionResolved` | 权限/提问已答复 | 仅清除对应请求 |
| `Stop` | 当前代理回合完成 | 全部子代理完成后 → `completed`（30s）→ `idle` |
| `Interrupt` / `StopFailure` | 用户取消或错误终止 | `idle`（不触发完成音） |
| `SessionEnd` | 会话结束 | 移除会话 |

整体状态优先级：`alert` > `working` > `sleeping`。

---

## 从源码构建

### 桌面端（Windows）

使用 VS 2022 的 x64 C++ 工具、Windows SDK、CMake（此生成器需要 3.21+）和 Git。克隆后、首次配置前，按 [device/README.md](device/README.md) 放置 Cubism Native SDK 5-r.5、GLEW 2.2.0 Windows 二进制包和 cpp-httplib v0.18.7 单头文件。其余桌面依赖由 CMake 按固定提交获取，也可以指定本地源码。

```powershell
git clone -b v2.0-dev https://github.com/marine841023/duty-on.git
cd duty-on
cmake -S device -B device/build -G "Visual Studio 17 2022" -A x64
cmake --build device/build --config Release --parallel 4

# 打包 NSIS 安装器、分发 ZIP 与 OTA 升级包（输出到 tools/dist/）
powershell -File tools/build-package.ps1
```

### 硬件设备端（ARM64 交叉编译）

```bash
# 需准备 tools/cross/ (Arm GNU 13.2) 与 device/sysroot/
cmake -G Ninja -S device -B device/build-cross \
  -DCMAKE_TOOLCHAIN_FILE=cmake/aarch64-toolchain.cmake \
  -DCMAKE_BUILD_TYPE=Release -DCPR_ENABLE_SSL=OFF
cmake --build device/build-cross -j
powershell .userdata/deploy-cross.ps1
```

### 运行回归测试

```powershell
# 从仓库根目录执行；无需 Cubism SDK 或 GLEW。
# C++ 后端与 Hook 安装器测试
cmake -S device/tests -B device/build/backend-tests -G "Visual Studio 17 2022" -A x64
cmake --build device/build/backend-tests --config Release --parallel 4
ctest --test-dir device/build/backend-tests -C Release --output-on-failure

# Hook 桥接脚本测试
node hooks/tests/bridge.test.cjs
node hooks/tests/opencode.test.cjs

# 云服务端 Go 测试
cd server; go test ./...
```

[完整回归测试记录及环境限制](docs/refactor-validation.md)

---

## 内存占用实测

| 版本 | 进程构成 | 工作集合计 | 私有内存合计 |
|---|---|---|---|
| 1.x（WebView2 架构） | `duty-on.exe` + 6 个 WebView2 进程 | ~465 MB | ~195 MB |
| **2.0（原生 C++17）** | **单进程 `dutyon-pet.exe`，无任何隐藏进程** | **~116 MB** | **~114 MB** |

---

## 参与贡献与许可证

- 欢迎提交 Issue 与 PR，详见 [CONTRIBUTING.md](CONTRIBUTING.md)。
- 源代码采用 [MIT](LICENSE) 许可；内置 Live2D 运行时与示例模型版权归 Live2D Inc. 所有，按其各自许可协议使用，详见 [NOTICE](NOTICE)。
