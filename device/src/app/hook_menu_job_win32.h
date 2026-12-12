#pragma once

#include <windows.h>
#include <atomic>
#include <cstdio>
#include <exception>
#include <mutex>
#include <string>
#include <thread>

#include "backend/hooks_installer.h"
#include "platform/dialog_kit.h"

namespace dutyon::app {

// Each command has one worker and one modal message loop. Only the render
// thread starts/stops workers; no job borrows the backend or window.
class HookMenuJob {
public:
    enum class Command { Install, Status };

    ~HookMenuJob() { stop(); }

    void start(Command command) {
        if (!done_) return;
        if (worker_.joinable()) worker_.join();
        done_ = false;
        worker_ = std::thread([this, command] {
            try {
                if (!stopping_) {
                    const bool install = command == Command::Install;
                    const std::wstring result = install ? installMessage() : statusMessage();
                    showUnlessStopping(result, install ? L"Duty On" : L"IDE 集成状态");
                }
            } catch (const std::exception& e) {
                std::fprintf(stderr, "[IDE] hook command failed: %s\n", e.what());
            }
            std::lock_guard<std::mutex> lock(dialog_mutex_);
            dialog_thread_ = 0;
            done_ = true;
        });
    }

private:
    void showUnlessStopping(const std::wstring& result, const wchar_t* title) {
        MSG msg;
        PeekMessageW(&msg, nullptr, 0, 0, PM_NOREMOVE); // Create this worker's queue.
        {
            std::lock_guard<std::mutex> lock(dialog_mutex_);
            if (stopping_) return;
            dialog_thread_ = GetCurrentThreadId();
        }
        dk::messageBox(nullptr, result, title, MB_OK | MB_ICONINFORMATION);
    }

    void stop() {
        if (!worker_.joinable()) return;
        stopping_ = true;
        {
            std::lock_guard<std::mutex> lock(dialog_mutex_);
            if (dialog_thread_) PostThreadMessageW(dialog_thread_, WM_QUIT, 0, 0);
        }
        worker_.join();
    }

    static std::wstring installMessage() {
        return backend::installHooks(backend::resolveHooksSourceDir()).success
            ? L"IDE 集成安装完成" : L"IDE 集成安装失败，请重试";
    }

    static std::wstring statusMessage() {
        const auto s = backend::isHooksInstalled();
        std::wstring msg = s.bridge_exists ? L"" : L"桥接脚本缺失，请重新安装 IDE 集成。\r\n\r\n";
        const auto row = [&](const wchar_t* name, bool on) {
            msg += name;
            msg += on ? L"：已接入\r\n" : L"：未接入\r\n";
        };
        row(L"Trae", s.hooks_exist);
        row(L"Qoder", s.qoder_hooks_exist);
        row(L"Cursor", s.cursor_hooks_exist);
        row(L"Codex", s.codex_hooks_exist);
        row(L"OpenCode", s.opencode_plugin_exist);
        row(L"Claude Code", s.claude_hooks_exist);
        row(L"Antigravity", s.antigravity_hooks_exist);
        return msg + L"\r\n未接入通常是因为这台电脑上没有装对应的工具。";
    }

    std::thread worker_;
    std::mutex dialog_mutex_;
    DWORD dialog_thread_ = 0;
    std::atomic<bool> done_{true}, stopping_{false};
};

} // namespace dutyon::app
