#pragma once
#ifdef _WIN32
#ifndef NOMINMAX
#define NOMINMAX
#endif
#include <windows.h>
#include <filesystem>
#include <string>

namespace dutyon {
// Stage in the same directory. Never open the live file for writing.
inline bool atomicWritePrivate(const std::string& path, const std::string& data) {
    const std::filesystem::path target(path);
    auto parent = target.parent_path();
    if (parent.empty()) parent = L".";
    std::error_code ec;
    std::filesystem::create_directories(parent, ec);
    wchar_t temp[MAX_PATH]{};
    if (ec || !GetTempFileNameW(parent.c_str(), L"dut", 0, temp)) return false;
    HANDLE h = CreateFileW(temp, GENERIC_WRITE, 0, nullptr, OPEN_EXISTING,
                           FILE_ATTRIBUTE_NORMAL, nullptr);
    bool ok = h != INVALID_HANDLE_VALUE;
    if (ok) {
        DWORD written = 0;
        ok = data.size() <= MAXDWORD &&
             WriteFile(h, data.data(), static_cast<DWORD>(data.size()), &written, nullptr) &&
             written == data.size() && FlushFileBuffers(h);
        if (!CloseHandle(h)) ok = false;
    }
    if (ok) ok = MoveFileExW(temp, target.c_str(), MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH);
    if (!ok) DeleteFileW(temp);
    return ok;
}
} // namespace dutyon
#else

#include <cerrno>
#include <cstdio>
#include <cstdlib>
#include <filesystem>
#include <string>
#include <fcntl.h>
#include <sys/stat.h>
#include <unistd.h>

namespace dutyon {

// Upgrade files created by older versions without rewriting credentials.
// Do not change permissions of a symlink target or a non-regular file.
inline bool restrictPrivateFile(const std::string& path) {
    const int fd = open(path.c_str(), O_RDONLY | O_CLOEXEC | O_NOFOLLOW | O_NONBLOCK);
    if (fd < 0) return false;
    struct stat st{};
    const bool ok = fstat(fd, &st) == 0 && S_ISREG(st.st_mode) && fchmod(fd, 0600) == 0;
    close(fd);
    return ok;
}

// Same-directory rename keeps the previous file intact on a failed write.
// Credentials are private from creation; fsync covers both data and rename.
inline bool atomicWritePrivate(const std::string& path, const std::string& data) {
    std::error_code ec;
    const auto parent = std::filesystem::path(path).parent_path();
    std::filesystem::create_directories(parent, ec);
    if (ec) return false;
    std::string temp = path + ".tmp.XXXXXX";
    int fd = mkstemp(temp.data());
    if (fd < 0) return false;
    bool ok = fchmod(fd, 0600) == 0;
    size_t offset = 0;
    while (ok && offset < data.size()) {
        const auto n = write(fd, data.data() + offset, data.size() - offset);
        if (n < 0 && errno == EINTR) continue;
        if (n <= 0) { ok = false; break; }
        offset += static_cast<size_t>(n);
    }
    if (ok) ok = fsync(fd) == 0;
    if (close(fd) != 0) ok = false;
    if (ok) ok = rename(temp.c_str(), path.c_str()) == 0;
    if (!ok) { unlink(temp.c_str()); return false; }
    int dir = open(parent.c_str(), O_RDONLY | O_DIRECTORY | O_CLOEXEC);
    if (dir < 0) return false;
    ok = fsync(dir) == 0;
    close(dir);
    return ok;
}
} // namespace dutyon
#endif
