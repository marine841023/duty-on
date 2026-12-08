#pragma once

// ---------------------------------------------------------------------------
// 后端集中配置常量 —— 从 src-tauri/src/config.rs 1:1 移植。
// 仅后端使用；客户端渲染侧常量在 ui_renderer.cpp 内联。
// ---------------------------------------------------------------------------

#include <cstdint>

namespace dutyon::backend::bc {

// ===== HTTP 服务 =====
constexpr uint16_t kPort = 17521;
constexpr const char* kHost = "127.0.0.1";

// ===== 设备发现（Wi-Fi 配对码方案）=====
// 设备入网后 UDP 广播 DUTYON_DISCOVER <device_id> 到此端口，后端监听并
// 单播回 DUTYON_OFFER <kPort> <paired>；设备据回包源 IP + kPort 组 base_url。
// 必须与设备端 config.h 的 kDiscoveryPort 一致（见 net/pc_discovery.cpp）。
constexpr uint16_t kDiscoveryPort = 17522;

// ===== 状态超时（毫秒）=====
constexpr uint64_t kCompletedDisplayMs = 30 * 1000;
// Working 会话静默这么久后降为 Idle。必须宽松：Qoder 的 ask-user 对话框
// （完全不发 hook 事件）会让会话合法地静默几分钟。
constexpr uint64_t kWorkingTimeout = 3 * 60 * 1000;
// Thinking（LLM 生成期）单独放宽：UserPromptSubmit / PostToolUse 之后到下一
// 个事件之间完全静默，时长 = 回复生成耗时。实测（hook-received.log）：
// PostToolUse 后 LLM 连续生成 3 分 52 秒才发出下一 PreToolUse —— 3 分钟
// 工作超时把还在生成的会话误判为空闲（用户反馈"项目正在跑却显示空闲"）。
// 长分析/长代码生成动辄 5-10 分钟，降级兜底相应放宽。
constexpr uint64_t kThinkingTimeout = 10 * 60 * 1000;
constexpr uint64_t kSessionTimeout = 10 * 60 * 1000;  // 静默 10 分钟删除会话
// 工具执行中（PreToolUse 已到、PostToolUse 未到）的放宽超时。实测
// （~/.dutyon/hook-received.log 抓包）：工具执行期 Pre/Post 之间完全静默
// 是常态 —— 长构建、长测试、子代理跑长命令动辄几分钟（子代理工具调用
// 与主代理同 session 发 hook，agent_id 不同）；3 分钟工作超时会在工具
// 还在跑时把宠物置睡（用户反馈"子代理还在执行就变空闲"）。
// 有 pending 工具的会话降级/删除超时放宽到此值。
constexpr uint64_t kToolRunningTimeout = 15 * 60 * 1000;
constexpr uint64_t kAlertReminder = 60 * 1000;        // alert 状态下每分钟重提醒
// 提醒最多播放两轮（首轮 + 一次重提醒）；仍无响应则抑制 alert、回落 working，
// 避免待确认被搁置时宠物无限期停在 alert 反复打扰。
constexpr int kAlertMaxRounds = 2;
constexpr uint64_t kCleanupIntervalMs = 30 * 1000;    // 清理定时器节拍

// ===== 系统监控 =====
constexpr uint64_t kMonitorIntervalMs = 1500;  // 采样间隔（秒以上才有意义的 CPU%）

// ===== Hook 桥接 =====
constexpr uint64_t kBridgeTimeoutSec = 5;
// 写入 ~/.trae-cn/hooks.json 的事件（与安装逻辑保持同步）
inline const char* const kHookEvents[] = {
    "SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "Stop", "Notification",
};
constexpr int kHookEventsCount = sizeof(kHookEvents) / sizeof(kHookEvents[0]);

// 写入 ~/.qoder 与 ~/.qoder-cn 的 settings.json 的事件。经对撞实测（Qoder IDE
// 与 Qoder CN IDE 同为 1.32.0、同一 agent 二进制），两版 IDE 实际派发的 hook
// 事件完全一致，共 12 种（用二进制里的 "<Event> dispatch error" 常量验证）——
// 远超 docs.qoder.cn/user-guide/hooks 所称"5 种"（那是过时的灵码旧文档）。
// 这里全部接上：工具失败(PostToolUseFailure)、会话起止(SessionStart/SessionEnd)、
// 子代理起止(SubagentStart/SubagentStop)、上下文压缩(PreCompact)，让状态机靠
// 真实信号推进，少依赖超时猜测。
// 注：TaskCompleted/TaskCreated/StopFailure/PermissionDenied/TeammateIdle/
// WorktreeCreate 等是 Qoder CLI 专属，IDE 二进制里没有，注册也不会触发。
inline const char* const kQoderHookEvents[] = {
    "SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PostToolUseFailure",
    "PermissionRequest", "Notification", "SubagentStart", "SubagentStop", "PreCompact",
    "Stop", "SessionEnd",
};
constexpr int kQoderHookEventsCount = sizeof(kQoderHookEvents) / sizeof(kQoderHookEvents[0]);

// 写入 ~/.cursor/hooks.json 的事件：Cursor 用自己的 camelCase 事件名和更
// 扁平的 schema；桥接脚本把它们归一化为状态机认识的规范名：
//   sessionStart -> SessionStart / beforeSubmitPrompt -> UserPromptSubmit /
//   preToolUse -> PreToolUse / postToolUse -> PostToolUse / stop -> Stop
inline const char* const kCursorHookEvents[] = {
    "sessionStart", "beforeSubmitPrompt", "preToolUse", "postToolUse", "stop",
    "sessionEnd", "postToolUseFailure", "subagentStart", "subagentStop", "preCompact",
};
constexpr int kCursorHookEventsCount = sizeof(kCursorHookEvents) / sizeof(kCursorHookEvents[0]);

// 写入 ~/.codex/hooks.json 的事件：与 Trae 同名同 schema，无需归一化。
inline const char* const kCodexHookEvents[] = {
    "SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "Stop", "PermissionRequest",
    "Interrupt", "SessionEnd", "SubagentStart", "SubagentStop", "PreCompact", "PostCompact",
    "PreModelRequest", "PostModelRequest",
};
constexpr int kCodexHookEventsCount = sizeof(kCodexHookEvents) / sizeof(kCodexHookEvents[0]);

// 写入 Claude Code settings.json（~/.claude 或 $CLAUDE_CONFIG_DIR）的事件。
// 与 Trae 同为 Claude 风格 schema，无需归一化。StopFailure = 回合因 API 错误
// 结束（按 Stop 处理）；子代理内的工具事件带 agent_id，与 SubagentStart/Stop
// 配对。用户按 Esc 中断不触发任何 hook，由 idle_prompt 通知或超时兜底。
inline const char* const kClaudeHookEvents[] = {
    "SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PostToolUseFailure",
    "PermissionRequest", "Notification", "SubagentStart", "SubagentStop", "PreCompact",
    "PostCompact", "Stop", "StopFailure", "SessionEnd",
};
constexpr int kClaudeHookEventsCount = sizeof(kClaudeHookEvents) / sizeof(kClaudeHookEvents[0]);

// 写入 ~/.gemini/config/hooks.json 的事件（Antigravity App / CLI / IDE 共用）。
// 顶层按具名 hook（"dutyon"）组织：SessionStart / PreInvocation / PostInvocation / Stop
// 为扁平 handler 列表；PreToolUse / PostToolUse 为带 matcher:"*" 的分组列表。
// 桥接脚本将 camelCase 载荷归一化为状态机规范名，并在 stdout 回写合法 JSON。
inline const char* const kAntigravityFlatHookEvents[] = {
    "SessionStart", "PreInvocation", "PostInvocation", "Stop",
};
constexpr int kAntigravityFlatHookEventsCount =
    sizeof(kAntigravityFlatHookEvents) / sizeof(kAntigravityFlatHookEvents[0]);
inline const char* const kAntigravityToolHookEvents[] = {
    "PreToolUse", "PostToolUse",
};
constexpr int kAntigravityToolHookEventsCount =
    sizeof(kAntigravityToolHookEvents) / sizeof(kAntigravityToolHookEvents[0]);

// OpenCode 插件目录（~/.config/opencode/plugins，无配置式 hook）
constexpr const char* kOpencodePluginSubdir = ".config/opencode/plugins";
constexpr const char* kOpencodePluginFilename = "dutyon-bridge.js";

// 调用即代表"等待用户输入"的同步工具（AskUserQuestion
// 就是它的 alert 信号：PreToolUse -> confirmation-needed，用户作答后的
// PostToolUse -> thinking）。
inline const char* const kAskUserTools[] = {
    "AskUserQuestion", "AskQuestion", "ask_question", "askQuestion", "request_user_input",
    "request_user_input_async",
};
constexpr int kAskUserToolsCount = sizeof(kAskUserTools) / sizeof(kAskUserTools[0]);

// 必须在 IDE 里点"运行"确认后才执行的工具（computer-use 卡片等）。
// Claude 风格 hook 在确认卡片出现时就触发 PreToolUse —— 即代理正被阻塞
// 等用户 —— 所以是 confirmation-needed 而非 tool-use。精确匹配（大小写
// 变体枚举）避免误伤名字里恰好含这些词的良性工具。
inline const char* const kConfirmTools[] = {
    // computer use 家族
    "computer_use", "computer-use", "computerUse", "ComputerUse", "COMPUTER_USE",
    "use_computer", "useComputer", "UseComputer", "computer", "Computer",
    // browser/desktop 自动化家族
    "browser_use", "browser-use", "browserUse", "BrowserUse", "browser", "Browser",
};
constexpr int kConfirmToolsCount = sizeof(kConfirmTools) / sizeof(kConfirmTools[0]);

// ===== Notification 分类（StateManager 事件聚合用）=====
// 官方完成类仅 idle_prompt（智能体完成当前任务）；其余为其他 IDE/旧版
// 兼容名。见 https://docs.trae.cn/ide/reference-for-hooks-configuration
inline const char* const kNotificationCompleteTypes[] = {"task_complete", "idle", "done", "idle_prompt"};
constexpr int kNotificationCompleteTypesCount = sizeof(kNotificationCompleteTypes) / sizeof(kNotificationCompleteTypes[0]);
// 官方等待用户类（TraeCode 文档全部 4 个）：permission_prompt（工具待确认）、
// document_review（Plan/Spec 文档审阅）、ask_user_question（提问等补充
// 信息）、browser_interaction（浏览器交互等待）。permission_request /
// confirmation / input_needed 为其他 IDE 兼容名。
inline const char* const kNotificationConfirmTypes[] = {
    "permission_request", "permission_prompt", "confirmation", "input_needed",
    "document_review", "ask_user_question", "browser_interaction",
    // Claude Code：MCP 服务器请求用户输入 / 后台代理等待输入
    "elicitation_dialog", "agent_needs_input",
};
constexpr int kNotificationConfirmTypesCount = sizeof(kNotificationConfirmTypes) / sizeof(kNotificationConfirmTypes[0]);

// 表明 Notification 在请求用户确认的关键词（覆盖"运行命令/执行命令"措辞 ——
// Trae IDE 的 "Trae wants to run command: ..." 即使没有 tool_name 也要触发 alert）
inline const char* const kNotificationConfirmKeywords[] = {
    "确认", "允许", "授权", "运行命令", "执行命令", "想要运行", "想要执行",
    "permission", "confirm", "allow", "approve",
    "run command", "execute command", "wants to run", "want to run",
    "wants to execute", "want to execute",
};
constexpr int kNotificationConfirmKeywordsCount = sizeof(kNotificationConfirmKeywords) / sizeof(kNotificationConfirmKeywords[0]);

// 歧义 Notification 只作信息更新，不结束工作或清理其他确认请求。

// ===== IDE 窗口扫描 =====
// 自适应间隔：有会话 4s，无会话 15s。
constexpr uint64_t kScanIntervalActiveMs = 4000;
constexpr uint64_t kScanIntervalIdleMs = 15000;
// 窗口标题形如 "<file> - <project> - Trae CN"；新版 Trae 改叫 "TraeCode CN"，两者都匹配。
constexpr const char* kTraeTitleSuffix = " - Trae CN";
constexpr const char* kTraeCodeTitleSuffix = " - TraeCode CN";
constexpr const char* kQoderTitleSuffix = " - Qoder";
// Qoder CN 版：进程叫 "Qoder CN IDE.exe"（另有 "Qoder CN.exe"），
// 窗口标题后缀 " - Qoder CN IDE"；配置目录 ~/.qoder-cn（国际版 ~/.qoder）
constexpr const char* kQoderCnIdeTitleSuffix = " - Qoder CN IDE";
constexpr const char* kQoderCnTitleSuffix = " - Qoder CN";
constexpr const char* kCursorTitleSuffix = " - Cursor";
// Cursor 3.x 独立的 Agents 面板窗口：无工作区时标题就叫 "Cursor Agents"
constexpr const char* kCursorAgentsTitle = "Cursor Agents";
constexpr const char* kCursorAgentsTitleSuffix = " - Cursor Agents";

} // namespace dutyon::backend::bc
