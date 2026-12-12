#pragma once

#include <csignal>
#include <cstdio>
#include <cstdlib>

#ifdef _WIN32
#include <windows.h>
#include <psapi.h>
#include "debug_diag.h"
#include "platform/dialog_kit.h"
#endif

namespace dutyon::app {

inline volatile std::sig_atomic_t running = true;
inline void requestStop(int) { running = false; }

#ifdef _WIN32
inline LONG WINAPI logCrash(EXCEPTION_POINTERS* ep) {
    const void* addr = ep->ExceptionRecord->ExceptionAddress;
    fprintf(stderr, "[CRASH] code=0x%08lX addr=%p\n",
            ep->ExceptionRecord->ExceptionCode, addr);
    HMODULE mods[256];
    DWORD needed = 0;
    if (EnumProcessModules(GetCurrentProcess(), mods, sizeof(mods), &needed)) {
        const DWORD n = needed / sizeof(HMODULE);
        for (DWORD i = 0; i < n && i < 256; i++) {
            MODULEINFO mi;
            char name[MAX_PATH];
            if (GetModuleInformation(GetCurrentProcess(), mods[i], &mi, sizeof(mi)) &&
                GetModuleFileNameA(mods[i], name, MAX_PATH)) {
                const auto* base = static_cast<const BYTE*>(mi.lpBaseOfDll);
                if (reinterpret_cast<const BYTE*>(addr) >= base &&
                    reinterpret_cast<const BYTE*>(addr) < base + mi.SizeOfImage) {
                    fprintf(stderr, "[CRASH] module: %s + 0x%tx\n", name,
                            reinterpret_cast<const BYTE*>(addr) - base);
                    break;
                }
            }
        }
    }
    fflush(stderr);
    return EXCEPTION_CONTINUE_SEARCH;
}
#endif

// Returns false for a duplicate instance, before acquiring any rendering resources.
inline bool initializeProcess() {
    // stdout/stderr 无缓冲（重定向到文件时也实时可见）
    setvbuf(stdout, nullptr, _IONBF, 0);
    setvbuf(stderr, nullptr, _IONBF, 0);

#ifdef _WIN32
    if (getenv("DUTYON_FT_PROBE") && getenv("DUTYON_FT_PROBE")[0] == '1')
        dutyon::FtProbe();

    // 单实例互斥：已有实例在运行则提示后退出。
    // 背景：曾因双实例共存出故障 —— 两个进程靠 SO_REUSEADDR 同时绑定
    // 17521 端口，IDE hook 事件被随机分流到不同实例，状态撕裂导致桌宠
    // "没反应"。句柄保持到进程退出由 OS 自动释放。
    const HANDLE kSingleInstanceMutex =
        CreateMutexA(nullptr, TRUE, "DutyOn.SingleInstance");
    if (kSingleInstanceMutex != nullptr &&
        GetLastError() == ERROR_ALREADY_EXISTS) {
        // 必须 MessageBoxW：项目按 /utf-8 编译，窄字符串走 ANSI(GBK) 解码会
        // 把 UTF-8 中文渲染成乱码
        dutyon::dk::messageBox(nullptr,
                    L"DutyOn 已经在运行中，请勿重复启动。\r\n\r\n"
                    L"DutyOn is already running.\r\n"
                    L"Check the desktop for the existing pet window.",
                    L"DutyOn", MB_OK | MB_ICONINFORMATION);
        CloseHandle(kSingleInstanceMutex);
        return false;
    }
    // nullptr（创建失败，如权限异常）时失败放行：宁可双实例也不误拒启动
#endif

    signal(SIGINT, requestStop);
    signal(SIGTERM, requestStop);
#ifndef _WIN32
    // aplay 管道断裂（声卡未就绪/意外退出）按 EPIPE 错误码处理，由
    // SoundPlayer 重建流；不能让默认 SIGPIPE 直接杀掉整个进程
    signal(SIGPIPE, SIG_IGN);
#endif
#ifdef _WIN32
    SetUnhandledExceptionFilter(logCrash);
#endif
    return true;
}

} // namespace dutyon::app
