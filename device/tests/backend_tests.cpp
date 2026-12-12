#include "backend/state_manager.h"
#include "backend/backend_config.h"
#include "backend/ide_scanner.h"
#ifdef _WIN32
#include "backend/hooks_installer.h"
#include "config/user_config.h"
#include <windows.h>
#include <cstdlib>
#include <filesystem>
#include <fstream>
#endif
#include <iostream>
#include <stdexcept>

using namespace dutyon::backend;
using nlohmann::json;

void check(bool condition, const char* message) {
    if (!condition) throw std::runtime_error(message);
}
HookEvent event(const std::string& name, const std::string& sid = "s1",
                const std::string& tool = "", const std::string& call = "") {
    json j = {{"session_id", sid}, {"hook_event_name", name}, {"ide", "codex"},
              {"cwd", "D:/projects/demo"}, {"tool_name", tool}, {"tool_use_id", call}};
    const auto ev = HookEvent::fromJson(j);
    check(ev.has_value(), "fixture event must parse");
    return *ev;
}
std::string status(StateManager& sm) {
    return sm.snapshotJson()["sessions"].at(0)["status"].get<std::string>();
}

void traeConfirmationTests() {
    StateManager sm([] { return 100000; });
    auto send = [&](const char* name, const char* call = "", const char* agent = "") {
        auto ev = event(name, "trae-session", *call ? "Bash" : "", call);
        ev.ide = IdeKind::Trae;
        if (*agent) ev.agent_id = agent;
        if (ev.hook_event_name == "Notification") {
            ev.notification_type = "permission_prompt";
            ev.message = "Agent is waiting for your answer";
        }
        sm.handleHookEvent(ev);
    };
    send("UserPromptSubmit");
    send("PreToolUse", "old-a");
    send("PreToolUse", "old-b");
    send("Notification");
    check(status(sm) == "confirmation-needed", "anonymous TRAE notification must alert");
    send("PostToolUse", "old-a");
    send("PostToolUse", "old-b");
    send("PostToolUse", "unmatched");
    send("PreToolUse", "child", "child-agent");
    send("PostToolUse", "child", "child-agent");
    check(status(sm) == "confirmation-needed", "old, unmatched and child completions must leave the prompt");
    send("PermissionRequest", "parallel");
    send("PreToolUse", "resumed");
    check(status(sm) == "confirmation-needed", "start alone must leave the prompt");
    send("PostToolUse", "resumed");
    check(status(sm) == "confirmation-needed", "explicit parallel permission must survive TRAE fallback");
    send("PostToolUse", "parallel");
    check(status(sm) == "thinking", "anonymous TRAE prompt must clear after same actor resumes");

    sm.resetAllToIdle();
    auto question = event("Notification", "trae-session", "", "question-call");
    question.ide = IdeKind::Trae;
    question.agent_id = "solo_agent";
    question.notification_type = "ask_user_question";
    question.message = "Agent is waiting for your answer";
    send("UserPromptSubmit", "", "solo_agent");
    send("PreToolUse", "earlier-call", "solo_agent");
    sm.handleHookEvent(question);
    send("PreToolUse", "earlier-call", "solo_agent");
    send("PostToolUse", "earlier-call", "solo_agent");
    check(status(sm) == "confirmation-needed", "work already running when TRAE asked must not hide the question");
    send("PreToolUse", "next-call", "solo_agent");
    check(status(sm) == "tool-use" && !sm.petStatus().has_confirmation &&
              sm.snapshotJson()["sessions"].at(0)["alertMessage"].is_null(),
          "TRAE's fresh call under the same agent must take over the question display and alert");
    send("PostToolUse", "next-call", "solo_agent");
    const auto alert_seq = sm.petStatus().alert_seq;
    sm.handleHookEvent(question);
    check(status(sm) == "thinking" && sm.petStatus().alert_seq == alert_seq,
          "between tools, a repeated TRAE question must not restore a stale alert");
    question.notification_type = "idle_prompt";
    question.tool_use_id.reset();
    sm.handleHookEvent(question);
    check(status(sm) == "idle", "a deferred TRAE question must not prevent the turn from ending");

    question.notification_type = "ask_user_question";
    question.tool_use_id = "another-question";
    send("UserPromptSubmit", "", "solo_agent");
    sm.handleHookEvent(question);
    send("SubagentStart", "", "child-agent");
    check(status(sm) == "thinking" && !sm.petStatus().has_confirmation,
          "an active TRAE child must take priority over its parent's question");
    send("PreToolUse", "child-work", "child-agent");
    check(status(sm) == "tool-use", "TRAE child work must display as executing");
    send("PermissionRequest", "child-permission", "child-agent");
    check(status(sm) == "confirmation-needed", "the child's actual permission request must still alert");
    send("PostToolUse", "child-permission", "child-agent");
    send("SubagentStop", "", "child-agent");
    check(status(sm) == "confirmation-needed", "an unanswered TRAE question must show after the child stops");
}

void lateCompletionTests() {
    for (auto ide : {IdeKind::Trae, IdeKind::Qoder, IdeKind::Cursor, IdeKind::Codex,
                     IdeKind::Claude, IdeKind::OpenCode, IdeKind::Antigravity}) {
        for (bool pending : {false, true}) {
            for (std::string terminal : {"Stop", "Interrupt", "StopFailure", "SessionEnd"}) {
                uint64_t now = 0;
                StateManager sm([&] { return now; });
                auto send = [&](const char* name) {
                    auto e = event(name);
                    e.ide = ide;
                    e.turn_id = "turn";
                    sm.handleHookEvent(e);
                };
                send(ide == IdeKind::Antigravity ? "PreModelRequest" : "UserPromptSubmit");
                send("PreToolUse");
                if (!pending) send("PostToolUse");
                now += (pending ? bc::kToolRunningTimeout : bc::kSessionTimeout) + 1;
                sm.cleanupStaleSessions();
                check(sm.sessionCount() == 0, "inactive task should disappear from UI");
                send(terminal.c_str());
                send("Stop");
                check(sm.petStatus().completion_seq.value() == (terminal == "Stop" ? 1u : 0u),
                      "late success must count once; cancellation/failure/closure must stay silent");
            }
        }
    }
}

void completionTests() {
    uint64_t now = 100000;
    StateManager sm([&] { return now; });
    auto send = [&](const char* name, const char* sid) { sm.handleHookEvent(event(name, sid)); };
    auto sequence = [&] { return sm.petStatus().completion_seq.value(); };

    // The UI deduplicates sessions from the same project. Their completion
    // messages must still be separate, including between successive polls.
    send("UserPromptSubmit", "first");
    send("UserPromptSubmit", "second");
    const auto before_first = sm.version();
    send("Stop", "first");
    check(sequence() == 1 && sm.petStatus().overall_state == "working" && sm.version() > before_first,
          "the first parallel task must complete while the pet still shows working");
    send("Stop", "first");
    check(sequence() == 1, "a duplicate stop must not announce completion again");

    now += 10000;
    sm.expireCompletedSessions();
    send("UserPromptSubmit", "third");
    send("Stop", "second");
    auto notification = event("Notification", "third");
    notification.notification_type = "task_complete";
    sm.handleHookEvent(notification);
    send("Stop", "third");
    check(sequence() == 3 && sm.snapshotJson()["completionSeq"] == 3,
          "polling must retain both finishes and deduplicate notification followed by stop");

    check(status(sm) == "completed" && sm.petStatus().sessions.at(0).status == "completed",
          "local and network snapshots must display a recent completion");
    now += 20000;
    sm.expireCompletedSessions();
    check(status(sm) == "completed", "an earlier finish expiring must leave newer completions visible");
    const auto completed_version = sm.version();
    now += 9999;
    sm.expireCompletedSessions();
    check(status(sm) == "completed" && sm.version() == completed_version, "keep completed for the full 30 seconds");
    ++now;
    sm.expireCompletedSessions();
    check(status(sm) == "idle" && sm.version() > completed_version && sequence() == 3,
          "expiry must publish idle without a hook or another completion sound");

    send("UserPromptSubmit", "third");
    send("Stop", "third");
    check(sequence() == 4, "the next turn in the same session must also announce completion");
    send("UserPromptSubmit", "third");
    now += 30000;
    sm.expireCompletedSessions();
    check(status(sm) == "thinking", "new work must supersede the previous completion window");
    send("UserPromptSubmit", "cancelled");
    send("Interrupt", "cancelled");
    send("UserPromptSubmit", "closed");
    send("SessionEnd", "closed");
    send("UserPromptSubmit", "failed");
    send("StopFailure", "failed");
    send("UserPromptSubmit", "parent");
    auto child = event("SubagentStart", "parent");
    child.agent_id = "child";
    sm.handleHookEvent(child);
    child.hook_event_name = "Stop";
    sm.handleHookEvent(child);
    sm.resetAllToIdle();
    check(sequence() == 4, "cancelling, closing, failing, ending a child or resetting must not complete a task");
}

void stateTests() {
    uint64_t now = 100000;
    StateManager sm([&] { return now; });
    check(!HookEvent::fromJson({{"session_id", "x"}, {"hook_event_name", "garbage"}}),
          "unknown event must not create a ghost");
    check(!event("PermissionRequest").tool_name, "absent optional string must stay absent");
    sm.handleHookEvent(event("UserPromptSubmit"));
    sm.handleHookEvent(event("PreToolUse", "s1", "Bash", "a"));
    sm.handleHookEvent(event("PreToolUse", "s1", "Bash", "b"));
    sm.handleHookEvent(event("PreToolUse", "s1", "Bash", "b")); // duplicate delivery
    sm.handleHookEvent(event("PostToolUse", "s1", "Bash", "a"));
    check(status(sm) == "tool-use", "one completion must not clear another parallel tool");
    sm.handleHookEvent(event("PermissionRequest", "s1", "Bash", "b"));
    check(status(sm) == "confirmation-needed", "permission must alert");
    sm.handleHookEvent(event("PreModelRequest"));
    check(status(sm) == "confirmation-needed", "parallel model event must not clear alert");
    sm.handleHookEvent(event("PreToolUse", "s1", "Bash", "parallel"));
    check(status(sm) == "confirmation-needed", "parallel tool start must not clear alert");
    sm.handleHookEvent(event("PostToolUse", "s1", "Bash", "parallel"));
    check(status(sm) == "confirmation-needed", "unrelated tool completion must not clear permission");
    sm.handleHookEvent(event("PostToolUse", "s1", "Bash", "b"));
    check(status(sm) == "thinking", "matching completion must clear permission and pending tool");

    sm.handleHookEvent(event("PreToolUse", "s1", "computer_use", "c"));
    check(status(sm) == "tool-use", "Codex computer use does not imply waiting for permission");
    sm.handleHookEvent(event("Interrupt"));
    check(status(sm) == "idle", "interrupt must finish turn immediately");
    sm.handleHookEvent(event("PostToolUse", "s1", "request_user_input", "c"));
    sm.handleHookEvent(event("PreModelRequest"));
    check(status(sm) == "idle", "late events must not revive interrupted turn");
    auto late_compact = event("SessionStart"); late_compact.source = "compact";
    sm.handleHookEvent(late_compact);
    check(status(sm) == "idle", "late compaction must not revive interrupted turn");

    auto prompt = event("UserPromptSubmit"); prompt.turn_id = "new-turn";
    sm.handleHookEvent(prompt);
    auto old_stop = event("Stop"); old_stop.turn_id = "old-turn";
    sm.handleHookEvent(old_stop);
    check(status(sm) == "thinking", "old turn Stop must not finish new turn");
    auto compact = event("SessionStart"); compact.source = "compact";
    sm.handleHookEvent(compact);
    check(status(sm) == "thinking", "compact SessionStart is not idle");
    sm.handleHookEvent(event("PreToolUse", "s1", "request_user_input", "q"));
    check(status(sm) == "confirmation-needed", "Codex input request must alert");
    sm.handleHookEvent(event("SessionEnd"));
    check(sm.sessionCount() == 0, "SessionEnd must remove session");
    sm.handleHookEvent(event("PostModelRequest"));
    check(sm.sessionCount() == 0, "late event must not recreate ended session");
    sm.handleHookEvent(late_compact);
    check(sm.sessionCount() == 0, "late compaction must not recreate ended session");

    sm.handleHookEvent(event("UserPromptSubmit"));
    const auto before_question = sm.snapshotJson()["alertSeq"].get<uint64_t>();
    sm.handleHookEvent(event("PreToolUse", "s1", "functions.request_user_input_async", "async-a"));
    check(status(sm) == "confirmation-needed", "namespaced async question must alert");
    check(sm.snapshotJson()["alertSeq"].get<uint64_t>() == before_question + 1,
          "async question must emit an alert event");
    sm.handleHookEvent(event("PostToolUse", "s1", "functions.request_user_input_async", "async-a"));
    sm.handleHookEvent(event("PreToolUse", "s1", "exec_command", "background"));
    sm.handleHookEvent(event("PostToolUse", "s1", "exec_command", "background"));
    check(status(sm) == "confirmation-needed", "async return and continued work must retain question");
    sm.handleHookEvent(event("Stop"));
    check(status(sm) == "confirmation-needed", "assistant ending turn does not answer async question");
    sm.handleHookEvent(event("PreToolUse", "s1", "exec_command", "late-before-answer"));
    check(status(sm) == "confirmation-needed", "late tools cannot replace a stopped turn's question");
    sm.handleHookEvent(event("PermissionResolved", "s1", "functions.request_user_input_async", "async-a"));
    sm.handleHookEvent(event("PreToolUse", "s1", "exec_command", "late-tool"));
    check(status(sm) == "idle", "resolved stopped turn must ignore late tools");
    sm.handleHookEvent(event("UserPromptSubmit"));
    sm.handleHookEvent(event("PreToolUse", "s1", "request_user_input_async", "async-b"));
    sm.handleHookEvent(event("PostToolUseFailure", "s1", "request_user_input_async", "async-b"));
    check(status(sm) == "thinking", "failed async request must not leave a phantom question");
    sm.handleHookEvent(event("PreToolUse", "s1", "request_user_input_async", "async-c"));
    sm.handleHookEvent(event("UserPromptSubmit"));
    check(status(sm) == "thinking", "user reply starts a new turn and clears its async questions");
    sm.handleHookEvent(event("SessionEnd"));

    sm.handleHookEvent(event("UserPromptSubmit"));
    const auto last_event = sm.snapshotJson()["lastEventAt"];
    CliLiveness alive; alive.scan_succeeded = true; alive.codex_alive = true;
    now += bc::kThinkingTimeout + 1;
    sm.syncCliLiveness(alive);
    check(sm.snapshotJson()["lastEventAt"] == last_event, "process scan is not a hook event");
    sm.cleanupStaleSessions();
    check(sm.snapshotJson()["overallState"] == "sleeping", "alive process must not make stale turn immortal");
    check(sm.sessionCount() == 0, "stale session must expire despite another live Codex");

    sm.handleHookEvent(event("UserPromptSubmit"));
    CliLiveness absent; absent.scan_succeeded = true;
    sm.syncCliLiveness(absent);
    sm.syncCliLiveness(CliLiveness{}); // failed enumeration breaks consecutive misses
    sm.syncCliLiveness(absent);
    check(sm.sessionCount() == 1, "failed scan must not count as process exit");
    sm.syncCliLiveness(absent);
    check(sm.sessionCount() == 0, "two successful missing scans remove crashed agent");

    sm.handleHookEvent(event("PreToolUse", "s1", "Bash", "long"));
    now += bc::kThinkingTimeout + 1;
    sm.cleanupStaleSessions();
    check(sm.sessionCount() == 1 && status(sm) == "tool-use", "long running tools need extended timeout");
    sm.resetAllToIdle();
    now += bc::kSessionTimeout + 1;
    sm.cleanupStaleSessions();
    check(sm.sessionCount() == 0, "reset must clear pending tools");

    auto one = event("UserPromptSubmit", "one"); one.project_path = "D:/one/demo";
    auto two = event("UserPromptSubmit", "two"); two.project_path = "D:/two/demo";
    sm.handleHookEvent(one); sm.handleHookEvent(two);
    check(sm.petStatus().session_count == 2, "same folder basename in different paths must not merge");
    now -= 5000;
    sm.cleanupStaleSessions();
    check(sm.sessionCount() == 2, "clock rollback must not underflow timeout");

    check(cliProcessIde(L"CODEX.EXE") == IdeKind::Codex, "exact binary match ignores case");
    for (const auto* name : {L"codex-relay.exe", L"codex-windows-sandbox-service.exe",
                            L"codex-computer-use.exe", L"codex-code-mode-host.exe", L"my-codex.exe"})
        check(!cliProcessIde(name), "helper processes must not keep Codex sessions alive");
}

void actorTests() {
    uint64_t now = 100000;
    StateManager sm([&] { return now; });
    auto send = [&](const std::string& name, const std::string& agent = "", const std::string& call = "", const std::string& request = "") {
        auto e = event(name, "actors", call.empty() ? "" : "Bash", call);
        if (!agent.empty()) e.agent_id = agent;
        if (!request.empty()) e.request_id = request;
        sm.handleHookEvent(e);
    };
    send("SessionStart", "root");
    send("UserPromptSubmit", "root");
    send("PreToolUse", "root", "same-call");
    send("SubagentStart", "child");
    send("PreToolUse", "child", "same-call");
    send("PermissionRequest", "child", "same-call", "q1");
    const auto first_seq = sm.petStatus().alert_seq;
    check(first_seq > 0, "new confirmation must increment reminder sequence");
    send("PostToolUse", "root", "same-call");
    check(status(sm) == "confirmation-needed", "same call ID in parent must not clear child confirmation");
    send("Stop", "root");
    check(status(sm) == "confirmation-needed", "parent Stop must preserve child confirmation");
    send("PermissionRequest", "child", "same-call", "q1");
    check(sm.petStatus().alert_seq == first_seq, "duplicate request must not replay sound");
    send("PermissionRequest", "child", "second-call", "q2");
    check(sm.petStatus().alert_seq == first_seq + 1, "additional request while alert must remind");
    send("PermissionResolved", "child", "", "q1");
    check(status(sm) == "confirmation-needed", "resolving one request must preserve the other");
    send("PermissionRequest", "child", "same-call", "q1");
    check(sm.petStatus().alert_seq == first_seq + 1, "late resolved request must not alert again");
    now += bc::kAlertReminder - 1; sm.checkAndRemindAlert();
    check(sm.petStatus().alert_seq == first_seq + 1, "reminder must respect interval");
    ++now; sm.checkAndRemindAlert();
    check(sm.petStatus().alert_seq == first_seq + 2, "ongoing confirmation must emit periodic reminder sequence");
    check(sm.snapshotJson()["alertSeq"] == sm.petStatus().alert_seq, "local and network reminder sequence must match");
    send("PostToolUseFailure", "child", "second-call");
    check(status(sm) == "tool-use", "failed call must clear its permission but keep other work");
    send("SubagentStop", "child");
    check(status(sm) == "idle", "finished child and finished parent must become idle");
    send("SubagentStart", "child");
    send("PermissionRequest", "child", "late");
    check(status(sm) == "idle", "duplicate lifecycle must not revive finished child");
    send("SessionEnd", "root");
    check(sm.sessionCount() == 0, "root SessionEnd with agent ID must delete conversation");

    send("UserPromptSubmit");
    send("PermissionRequest", "", "early", "early-request");
    check(status(sm) == "confirmation-needed", "permission before Pre must alert");
    send("PreToolUse", "", "early");
    send("PostToolUse", "", "unrelated");
    check(status(sm) == "confirmation-needed", "unrelated completion cannot clear early permission");
    send("PostToolUse", "", "early");
    send("PermissionRequest", "", "early", "late-request");
    check(status(sm) == "thinking", "permission for completed call must stay suppressed");
    auto notice = event("Notification", "actors");
    notice.notification_type = "document_review";
    sm.handleHookEvent(notice);
    send("PostToolUse", "", "unrelated");
    notice.notification_type = "idle_prompt";
    sm.handleHookEvent(notice);
    check(status(sm) == "confirmation-needed", "unbound review confirmation must survive unrelated completion notices");
    send("SubagentStart", "child2");
    send("PermissionRequest", "child2", "pending");
    send("Interrupt");
    send("PreToolUse", "child2", "late");
    send("SubagentStart", "previously-unseen-child");
    send("PermissionRequest", "previously-unseen-child", "late");
    check(status(sm) == "idle", "root interrupt must cancel whole tree and suppress late child work");

    sm.resetAllToIdle();
    auto child = event("UserPromptSubmit", "child-session");
    child.parent_session_id = "actors"; child.ide = IdeKind::OpenCode;
    sm.handleHookEvent(child);
    check(sm.sessionCount() == 1 && status(sm) == "thinking", "child sessions must aggregate under parent");
    now += bc::kThinkingTimeout + 1; sm.cleanupStaleSessions();
    check(sm.sessionCount() == 1 && status(sm) == "thinking", "active child needs longer silence allowance");
    child.hook_event_name = "SessionEnd"; sm.handleHookEvent(child);
    check(sm.sessionCount() == 1 && status(sm) == "idle", "child SessionEnd must not remove parent");

    sm.resetAllToIdle();
    auto cursor = event("UserPromptSubmit", "actors"); cursor.ide = IdeKind::Cursor;
    sm.handleHookEvent(cursor);
    cursor.hook_event_name = "SubagentStart"; cursor.agent_id = "unpairable-child";
    sm.handleHookEvent(cursor);
    cursor.hook_event_name = "Stop"; cursor.agent_id.reset();
    sm.handleHookEvent(cursor);
    check(status(sm) == "completed", "Cursor lifecycle without pairable stop must not leave ghost work");

    sm.resetAllToIdle();
    send("UserPromptSubmit");
    notice.notification_type.reset();
    notice.message = "progress updated";
    sm.handleHookEvent(notice);
    check(status(sm) == "thinking", "informational notification must not finish active work");
}

void claudeTests() {
    uint64_t now = 100000;
    StateManager sm([&] { return now; });
    auto send = [&](const std::string& name, const std::string& tool = "", const std::string& call = "",
                const std::string& agent = "", const std::string& type = "") {
        auto e = event(name, "claude", tool, call);
        e.ide = IdeKind::Claude;
        if (!agent.empty()) e.agent_id = agent;
        if (!type.empty()) e.notification_type = type;
        sm.handleHookEvent(e);
    };
    auto seq = [&] { return sm.petStatus().alert_seq; };
    check(ideKindFromStr("claude") == IdeKind::Claude, "claude must be a known IDE kind");
    send("SessionStart");
    send("UserPromptSubmit");
    check(sm.snapshotJson()["sessions"][0]["ide"] == "claude", "session must be badged as Claude Code");
    send("PreToolUse", "Bash", "t1");
    const auto before = seq();
    send("PermissionRequest", "Bash"); // Claude Code sends no tool_use_id here
    check(status(sm) == "confirmation-needed", "Claude permission dialog must alert");
    send("Notification", "", "", "", "permission_prompt");
    check(seq() == before + 1, "permission notification for the same dialog must not alert twice");
    send("PostToolUse", "Bash", "t1");
    check(status(sm) == "thinking", "approved tool finishing must clear ID-less Claude permission");

    send("PreToolUse", "AskUserQuestion", "q1");
    send("PermissionRequest", "AskUserQuestion");
    check(seq() == before + 2, "question plus its permission event is one alert");
    send("PostToolUse", "AskUserQuestion", "q1");
    check(status(sm) == "thinking", "answered question must clear alert");

    send("SubagentStart", "", "", "worker");
    send("PreToolUse", "Bash", "c1", "worker");
    send("Stop");
    check(status(sm) == "tool-use", "main Stop must not hide a running Claude subagent");
    send("PostToolUse", "Bash", "c1", "worker");
    send("SubagentStop", "", "", "worker");
    check(status(sm) == "completed", "recently completed main turn must show after its child finishes");
    send("PreToolUse", "Bash", "wake");
    check(status(sm) == "tool-use", "Claude turn started without a prompt (background wake-up) must show work");
    send("StopFailure");
    check(status(sm) == "idle", "API error must end the turn");

    send("UserPromptSubmit");
    send("PreToolUse", "Bash", "t2");
    send("PermissionRequest", "Bash");
    send("Notification", "", "", "", "idle_prompt"); // user pressed Esc: no Stop hook
    check(status(sm) == "idle", "idle prompt must clear an abandoned Claude permission dialog");

    send("UserPromptSubmit");
    sm.syncDetectedWindows({});
    sm.syncDetectedWindows({});
    sm.syncDetectedWindows({});
    CliLiveness absent; absent.scan_succeeded = true;
    sm.syncCliLiveness(absent);
    sm.syncCliLiveness(absent);
    check(sm.sessionCount() == 1, "Claude sessions have no window or dedicated process to scan");
    send("SessionEnd");
    check(sm.sessionCount() == 0, "Claude SessionEnd must remove session");

    // Qoder 无工作区对话：目录名是随机 ID，且永远没有同名窗口
    auto quest = event("PreToolUse", "quest", "Read", "q1");
    quest.ide = IdeKind::Qoder;
    quest.project_path = "C:/Users/u/Documents/Qoder/2026-11-12/b8f041b1";
    quest.project_name = "b8f041b1";
    sm.handleHookEvent(quest);
    check(sm.snapshotJson()["sessions"][0]["projectName"] == "Qoder 对话",
        "random-ID folder must not be shown as a project name");
    for (int i = 0; i < 5; ++i) sm.syncDetectedWindows({});
    check(sm.sessionCount() == 1, "session that never had a window must survive window scans");
    sm.handleHookEvent(event("SessionEnd", "quest"));
    auto windowed = event("UserPromptSubmit", "win");
    windowed.ide = IdeKind::Qoder;
    windowed.project_path = "D:/work/shop";
    windowed.project_name = "shop";
    sm.handleHookEvent(windowed);
    sm.syncDetectedWindows({{"shop", IdeKind::Qoder}});
    for (int i = 0; i < 3; ++i) sm.syncDetectedWindows({});
    check(sm.sessionCount() == 0, "closing a window that was seen still removes its session");
}

void antigravityTests() {
    uint64_t now = 100000;
    StateManager sm([&] { return now; });
    auto send = [&](const std::string& name, const std::string& sid = "agy-1",
                    const std::string& tool = "", const std::string& call = "",
                    const std::string& path = "D:/work/demo", const std::string& project = "demo") {
        HookEvent e;
        e.session_id = sid;
        e.hook_event_name = name;
        e.project_path = path;
        e.project_name = project;
        e.ide = IdeKind::Antigravity;
        if (!tool.empty()) e.tool_name = tool;
        if (!call.empty()) e.tool_use_id = call;
        sm.handleHookEvent(e);
    };
    check(ideKindFromStr("antigravity") == IdeKind::Antigravity, "antigravity must be a known IDE kind");
    send("SessionStart");
    check(status(sm) == "idle", "Antigravity SessionStart must begin idle");
    check(sm.snapshotJson()["sessions"][0]["ide"] == "antigravity", "session must be badged as Antigravity");

    // Turn 1: PreInvocation -> tool -> ask_question alert -> answer -> PostInvocation -> Stop
    send("PreModelRequest");
    check(status(sm) == "thinking", "Antigravity PreInvocation must transition to thinking");
    send("PreToolUse", "agy-1", "run_command", "t1");
    check(status(sm) == "tool-use", "Antigravity PreToolUse must transition to tool-use");
    send("PostToolUse", "agy-1", "run_command", "t1");
    check(status(sm) == "thinking", "Antigravity PostToolUse must return to thinking");

    const auto seq0 = sm.petStatus().alert_seq;
    send("PreToolUse", "agy-1", "ask_question", "q1");
    check(status(sm) == "confirmation-needed", "Antigravity ask_question must alert");
    check(sm.petStatus().alert_seq == seq0 + 1, "ask_question must increment alertSeq");
    send("PostToolUse", "agy-1", "ask_question", "q1");
    check(status(sm) == "thinking", "answering ask_question must clear alert");

    send("PostModelRequest");
    check(status(sm) == "thinking", "Antigravity PostInvocation keeps session thinking");
    const auto comp0 = sm.petStatus().completion_seq.value_or(0);
    send("Stop");
    check(status(sm) == "completed", "Antigravity Stop must mark turn completed");
    check(sm.petStatus().completion_seq.value_or(0) == comp0 + 1, "Stop must increment completionSeq");

    // Turn 2: no UserPromptSubmit in Antigravity; PreInvocation starts the new turn
    send("PreModelRequest");
    check(status(sm) == "thinking", "Antigravity second turn must wake on PreInvocation after Stop");
    send("Stop");
    check(sm.petStatus().completion_seq.value_or(0) == comp0 + 2, "second turn Stop must increment completionSeq");

    // Turn 3: user cancel (Interrupt) must clear confirmation, then next PreInvocation wakes again
    send("PreModelRequest");
    send("PreToolUse", "agy-1", "ask_question", "q2");
    check(status(sm) == "confirmation-needed", "ask_question on turn 3 must alert");
    send("Interrupt");
    check(status(sm) == "idle", "Antigravity USER_CANCELED must return to idle without completion");
    check(sm.petStatus().completion_seq.value_or(0) == comp0 + 2, "canceled turn must not count as completed");
    send("PreModelRequest");
    check(status(sm) == "thinking", "Antigravity must resume on PreInvocation after Interrupt");

    // Turn 4: StopFailure -> idle, then PreToolUse directly wakes next turn
    send("StopFailure");
    check(status(sm) == "idle", "Antigravity error stop must return to idle");
    send("PreToolUse", "agy-1", "read_file", "t2");
    check(status(sm) == "tool-use", "Antigravity PreToolUse after StopFailure must show work");

    // Window scan and CLI liveness must not evict Antigravity sessions
    for (int i = 0; i < 3; ++i) sm.syncDetectedWindows({});
    CliLiveness absent; absent.scan_succeeded = true;
    sm.syncCliLiveness(absent);
    sm.syncCliLiveness(absent);
    check(sm.sessionCount() == 1, "Antigravity sessions must survive window and CLI scans");

    // Workspace-less conversation shows friendly Chinese fallback instead of "Unknown"
    send("PreModelRequest", "agy-noworkspace", "", "", "", "");
    const auto snap = sm.snapshotJson();
    bool found_fallback = false;
    for (const auto& s : snap["sessions"]) {
        if (s["sessionId"] == "agy-noworkspace" && s["projectName"] == "Antigravity 对话")
            found_fallback = true;
    }
    check(found_fallback, "workspace-less Antigravity chat must use friendly display name");
}

// 提醒两轮上限：首轮 + 一次重提醒后仍无响应 -> 抑制 alert 回落 working；
// 新确认重新武装；确认清掉后重置。
void alertRoundCapTests() {
    uint64_t now = 100000;
    StateManager sm([&] { return now; });
    sm.handleHookEvent(event("UserPromptSubmit"));
    sm.handleHookEvent(event("PreToolUse", "s1", "Bash", "a"));
    sm.handleHookEvent(event("PermissionRequest", "s1", "Bash", "a"));
    check(sm.petStatus().overall_state == "alert", "pending confirmation must alert");
    check(sm.petStatus().has_confirmation, "alert must expose confirmation");
    const auto seq0 = sm.petStatus().alert_seq;

    now += bc::kAlertReminder - 1; sm.checkAndRemindAlert();
    check(sm.petStatus().alert_seq == seq0, "reminder must respect interval");
    ++now; sm.checkAndRemindAlert();
    check(sm.petStatus().alert_seq == seq0 + 1, "second round must remind once");
    check(sm.petStatus().overall_state == "alert", "within cap must stay alert");
    now += bc::kAlertReminder; sm.checkAndRemindAlert();
    check(sm.petStatus().overall_state == "working", "after two rounds with no response must fall back to working");
    check(!sm.petStatus().has_confirmation, "suppressed alert must not expose confirmation");
    check(sm.snapshotJson()["hasConfirmation"] == false, "snapshot must carry suppressed confirmation flag");
    check(sm.petStatus().alert_seq == seq0 + 1, "suppressed alert must not remind again");
    now += bc::kAlertReminder; sm.checkAndRemindAlert();
    check(sm.petStatus().alert_seq == seq0 + 1, "fallback must stop periodic reminders");
    check(status(sm) == "confirmation-needed", "confirmation must remain actionable in session list");

    sm.handleHookEvent(event("PermissionRequest", "s1", "Bash", "b"));
    check(sm.petStatus().overall_state == "alert", "new confirmation must re-arm alert");
    check(sm.petStatus().has_confirmation, "re-armed alert must expose confirmation");
    const auto seq1 = sm.petStatus().alert_seq;
    now += bc::kAlertReminder; sm.checkAndRemindAlert();
    check(sm.petStatus().alert_seq == seq1 + 1, "re-armed alert must remind second round");
    now += bc::kAlertReminder; sm.checkAndRemindAlert();
    check(sm.petStatus().overall_state == "working", "re-armed alert must also cap at two rounds");

    sm.handleHookEvent(event("PostToolUse", "s1", "Bash", "b"));
    sm.handleHookEvent(event("PostToolUse", "s1", "Bash", "a"));
    check(!sm.petStatus().has_confirmation, "resolved confirmations must clear flag");
    sm.handleHookEvent(event("PermissionRequest", "s1", "Bash", "c"));
    check(sm.petStatus().overall_state == "alert", "after resolution a new confirmation must alert again");
}

#ifdef _WIN32
namespace fs = std::filesystem;
json readJson(const fs::path& path) { std::ifstream in(path); return json::parse(in); }
void writeJson(const fs::path& path, const json& j) { std::ofstream(path) << j.dump(2); }

// Scoped environment overrides: installer tests can only touch an isolated temporary home.
struct TestHome {
    fs::path path = fs::temp_directory_path() / (L"dutyon-hooks-测试-" + std::to_wstring(currentMillis()));
    std::wstring old_home = _wgetenv(L"USERPROFILE") ? _wgetenv(L"USERPROFILE") : L"";
    std::wstring old_codex = _wgetenv(L"CODEX_HOME") ? _wgetenv(L"CODEX_HOME") : L"";
    std::wstring old_claude = _wgetenv(L"CLAUDE_CONFIG_DIR") ? _wgetenv(L"CLAUDE_CONFIG_DIR") : L"";
    TestHome() {
        fs::create_directories(path / "custom codex");
        _wputenv_s(L"USERPROFILE", path.c_str());
        _wputenv_s(L"CODEX_HOME", (path / "custom codex").c_str());
        _wputenv_s(L"CLAUDE_CONFIG_DIR", (path / L"claude 配置").c_str());
    }
    ~TestHome() {
        _wputenv_s(L"USERPROFILE", old_home.c_str());
        _wputenv_s(L"CODEX_HOME", old_codex.c_str());
        _wputenv_s(L"CLAUDE_CONFIG_DIR", old_claude.c_str());
        std::error_code ec; fs::remove_all(path, ec);
    }
};

void configPersistenceTests() {
    TestHome home;
    const auto path = home.path / ".dutyon" / "config.json";
    fs::create_directories(path.parent_path());
    writeJson(path, {{"foreign", 17}});
    dutyon::UserConfigStore::saveFlip(true);
    auto original = readJson(path);
    check(original.at("flipHorizontal") == true && original.at("foreign") == 17,
          "atomic update preserves unrelated fields");

    HANDLE reader = CreateFileW(path.c_str(), GENERIC_READ, FILE_SHARE_READ, nullptr,
                                OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, nullptr);
    check(reader != INVALID_HANDLE_VALUE, "hold destination to simulate replace failure");
    dutyon::UserConfigStore::saveFlip(false);
    CloseHandle(reader);
    check(readJson(path) == original, "failed replace leaves original intact");
    check(std::distance(fs::directory_iterator(path.parent_path()), fs::directory_iterator{}) == 1,
          "failed replace cleans staging file");
    std::ofstream(path) << "{bad";
    dutyon::UserConfigStore::saveFlip(false);
    std::ifstream in(path);
    check(std::string(std::istreambuf_iterator<char>(in), {}) == "{bad", "preserve damaged config");
}

// Claude Code keeps hooks beside unrelated user settings (env, permissions).
void claudeInstallerTests(const std::string& hooks, const fs::path& home) {
    const auto path = home / L"claude 配置" / "settings.json";
    check(!fs::exists(path) && !fs::exists(home / ".claude"), "Claude Code must not be configured when absent");
    fs::create_directories(path.parent_path());
    json foreign = {{"type", "command"}, {"command", "echo keep-me"}};
    json settings = {{"env", {{"ANTHROPIC_BASE_URL", "https://example.invalid"}}},
                     {"permissions", {{"allow", json::array({"Bash(git status)"})}}},
                     {"hooks", {{"Stop", json::array({{{"hooks", json::array({foreign})}}})}}}};
    writeJson(path, settings);
    check(installHooks(hooks).success, "install with Claude Code present succeeds");
    const auto installed = readJson(path);
    check(installed["env"] == settings["env"] && installed["permissions"] == settings["permissions"],
          "Claude settings outside hooks must be preserved");
    check(!installed.contains("version"), "Claude settings.json takes no version field");
    check(installed["hooks"]["Stop"][0]["hooks"][0] == foreign, "user's own Claude hooks must be preserved");
    for (const auto* name : bc::kClaudeHookEvents) {
        const auto& handler = installed["hooks"][name].back()["hooks"][0];
        const auto command = handler["command"].get<std::string>();
        check(command.find("-Ide claude") != std::string::npos, "Claude hook must identify its source");
        check(handler["shell"] == "powershell", "Claude hook must not depend on Git Bash path parsing");
    }
    check(isHooksInstalled().claude_hooks_exist, "status must honor CLAUDE_CONFIG_DIR");
    const auto mtime = fs::last_write_time(path);
    check(installHooks(hooks).success && fs::last_write_time(path) == mtime,
          "Claude reinstall must not rewrite settings.json");
}

// Antigravity stores named hooks at top level in ~/.gemini/config/hooks.json.
void antigravityInstallerTests(const std::string& hooks, const fs::path& home) {
    const auto path = home / ".gemini" / "config" / "hooks.json";
    check(!fs::exists(path) && !fs::exists(home / ".gemini"),
          "Antigravity must not be configured when absent");
    check(!isHooksInstalled().antigravity_hooks_exist,
          "Antigravity status must be false when absent");

    fs::create_directories(path.parent_path());
    json user_linter = {{"PostToolUse", json::array({{{"matcher", "edit_file"},
        {"hooks", json::array({{{"type", "command"}, {"command", "./lint.sh"}}})}}})}};
    json disabled_gate = {{"enabled", false}, {"PreToolUse", json::array({{{"matcher", "run_command"},
        {"hooks", json::array({{{"type", "command"}, {"command", "./gate.sh"}}})}}})}};
    {
        std::ofstream out(path, std::ios::binary);
        out << "\xEF\xBB\xBF" << json({{"my-linter", user_linter}, {"safety-gate", disabled_gate}}).dump(2);
    }

    const auto r = installHooks(hooks);
    check(r.success && r.antigravity_hooks_path.has_value(),
          "install with Antigravity present succeeds");
    const auto installed = readJson(path);
    check(installed["my-linter"] == user_linter && installed["safety-gate"] == disabled_gate,
          "other top-level Antigravity hooks must be preserved");
    check(installed.contains("dutyon") && installed["dutyon"].is_object(),
          "Antigravity hooks.json must contain top-level dutyon hook");
    const auto& dutyon = installed["dutyon"];
    for (const auto* ev : bc::kAntigravityFlatHookEvents) {
        check(dutyon.contains(ev) && dutyon[ev].is_array() && dutyon[ev].size() == 1,
              "Antigravity flat event must contain one handler");
        const auto& handler = dutyon[ev][0];
        const auto cmd = handler["command"].get<std::string>();
        check(cmd.find("-Ide antigravity") != std::string::npos &&
              cmd.find(std::string("-HookEvent ") + ev) != std::string::npos,
              "Antigravity flat hook command must identify ide and event");
    }
    for (const auto* ev : bc::kAntigravityToolHookEvents) {
        check(dutyon.contains(ev) && dutyon[ev].is_array() && dutyon[ev].size() == 1,
              "Antigravity tool event must contain one matcher group");
        check(dutyon[ev][0]["matcher"] == "*", "Antigravity tool hook must match all tools");
        const auto& handler = dutyon[ev][0]["hooks"][0];
        const auto cmd = handler["command"].get<std::string>();
        check(cmd.find("-Ide antigravity") != std::string::npos &&
              cmd.find(std::string("-HookEvent ") + ev) != std::string::npos,
              "Antigravity tool hook command must identify ide and event");
    }
    check(isHooksInstalled().antigravity_hooks_exist,
          "status must report Antigravity hooks installed");
    const auto mtime = fs::last_write_time(path);
    check(installHooks(hooks).success && fs::last_write_time(path) == mtime,
          "Antigravity reinstall must be idempotent without rewriting hooks.json");

    // Disabled dutyon hook or unrelated description text must not count as active
    json disabled = installed;
    disabled["dutyon"]["enabled"] = false;
    writeJson(path, disabled);
    check(!isHooksInstalled().antigravity_hooks_exist,
          "disabled Antigravity hook must not report as installed");
    writeJson(path, {{"note", {{"description", ".dutyon/hooks/trae-hook-bridge.ps1"}}}});
    check(!isHooksInstalled().antigravity_hooks_exist,
          "non-event text in Antigravity hooks.json is not an installed hook");

    // Invalid JSON must be backed up and rebuilt cleanly
    {
        std::ofstream out(path, std::ios::binary | std::ios::trunc);
        out << "{invalid antigravity json";
    }
    const auto rebuilt = installHooks(hooks);
    check(rebuilt.success && rebuilt.warning.has_value(),
          "corrupt Antigravity hooks.json must be backed up and rebuilt with warning");
    check(isHooksInstalled().antigravity_hooks_exist,
          "rebuilt Antigravity hooks.json must report installed");
}

void installerTests(const std::string& hooks) {
    TestHome home;
    const auto path = home.path / "custom codex" / "hooks.json";
    json foreign = {{"type", "command"}, {"command", "echo keep-me"}, {"timeout", 9}};
    json other_app = {{"type", "command"}, {"command", "run .dutyon/other-script.ps1"}};
    json old = {{"type", "command"}, {"command", "powershell .dutyon/hooks/trae-hook-bridge.ps1"}};
    json shared = {{"matcher", "Bash"}, {"description", "keep group metadata"},
                   {"hooks", json::array({foreign, old, other_app})}};
    writeJson(path, {{"description", "user config"}, {"hooks", {{"PreToolUse", json::array({shared})}}}});
    const auto r = installHooks(hooks);
    check(r.success, r.error.value_or("installation failed").c_str());
    auto installed = readJson(path);
    check(!fs::exists(home.path / ".codex"), "CODEX_HOME must override default directory");
    const auto& group = installed["hooks"]["PreToolUse"][0];
    check(group["hooks"] == json::array({foreign, other_app}), "merge must preserve other handlers in same matcher");
    check(group["matcher"] == "Bash" && group["description"] == shared["description"], "merge must preserve group metadata");
    check(installed["description"] == "user config", "merge must preserve unrelated keys");
    for (const auto* name : bc::kCodexHookEvents) {
        const auto& handler = installed["hooks"][name].back()["hooks"][0];
        check(handler["command"].get<std::string>().find("$env:") == std::string::npos,
              "hook command must not depend on parent shell env expansion");
        check(handler["command"].get<std::string>().find(home.path.u8string()) != std::string::npos,
              "hook command must preserve Chinese paths and spaces");
    }
    check(installed["hooks"]["Interrupt"][0]["hooks"][0]["timeout"] == 3, "Interrupt timeout must fit Codex limit");
    check(installed["hooks"]["SessionEnd"][0]["hooks"][0]["timeout"] == 3, "SessionEnd timeout must fit Codex limit");
    auto mtime = fs::last_write_time(path);
    check(installHooks(hooks).success, "second install succeeds");
    check(readJson(path) == installed && fs::last_write_time(path) == mtime, "reinstall must be idempotent without rewriting config");
    check(isHooksInstalled().codex_hooks_exist, "status must honor CODEX_HOME");
    writeJson(path, {{"description", ".dutyon/hooks/trae-hook-bridge.ps1"}, {"hooks", json::object()}});
    check(!isHooksInstalled().codex_hooks_exist, "text in description is not an installed hook");
    claudeInstallerTests(hooks, home.path);
    antigravityInstallerTests(hooks, home.path);
    check(scanCliProcesses().scan_succeeded, "real Windows process enumeration must complete");
    const auto trae_path = home.path / ".trae-cn" / "hooks.json";
    const auto seconds = currentMillis() / 1000;
    for (uint64_t offset = 0; offset < 10; ++offset)
        fs::create_directory(fs::path(trae_path.wstring() + L".dutyon-backup-" +
                                     std::to_wstring(seconds + offset)));
    std::ofstream(trae_path) << "invalid original config";
    check(!installHooks(hooks).success, "backup failure must abort configuration replacement");
    std::ifstream original(trae_path);
    const std::string unchanged((std::istreambuf_iterator<char>(original)), {});
    check(unchanged == "invalid original config", "failed backup must preserve original bytes");
    original.close();
    writeJson(trae_path, {{"hooks", "invalid hooks shape"}});
    check(!installHooks(hooks).success, "backup failure must also preserve invalid hooks shape");
    check(readJson(trae_path)["hooks"] == "invalid hooks shape", "invalid hooks must remain unchanged");
}
#endif

int main(int argc, char** argv) {
    try {
        stateTests();
        completionTests();
        lateCompletionTests();
        traeConfirmationTests();
        actorTests();
        claudeTests();
        antigravityTests();
        alertRoundCapTests();
#ifdef _WIN32
        check(argc == 2, "pass hooks source directory");
        configPersistenceTests();
        installerTests(argv[1]);
#endif
        std::cout << "All backend regression checks passed\n";
        return 0;
    } catch (const std::exception& e) {
        std::cerr << "FAIL: " << e.what() << '\n';
        return 1;
    }
}
