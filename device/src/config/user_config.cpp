// 1.x 用户数据复用实现：~/.dutyon/config.json 读写 + Live2D 模型目录枚举。
// 后端（duty-on.exe）的 HTTP API 不暴露配置端点（1.x 走 Tauri IPC），
// 客户端直接读写文件 —— 后端仅在 Tauri 命令触发时写配置，2.0 无 WebView
// 调用路径，双写冲突可忽略。

#include "config/user_config.h"

#include <algorithm>
#include <cstdio>
#include <cstdlib>
#include <filesystem>
#include <fstream>
#include <sstream>
#include <limits>
#include <mutex>
#include "platform/atomic_file.h"

#include <nlohmann/json.hpp>

namespace dutyon {

namespace fs = std::filesystem;
using json = nlohmann::json;

namespace {

bool validInt(const json& value) {
    if (!value.is_number_integer()) return false;
    if (value.is_number_unsigned())
        return value.get<uint64_t>() <= static_cast<uint64_t>(std::numeric_limits<int>::max());
    const auto n = value.get<int64_t>();
    return n >= std::numeric_limits<int>::min() && n <= std::numeric_limits<int>::max();
}

std::string homeDir() {
    const char* home = getenv("USERPROFILE");
    if (!home) home = getenv("HOME");
    return home ? std::string(home) : std::string();
}

std::string configPath() {
    const std::string home = homeDir();
    if (home.empty()) return "config.json";
    return home + "/.dutyon/config.json";
}

std::mutex config_write_mutex;

// 读-改-写：只改一个字段，保留文件其余内容（含 1.x 独有字段）
template <typename Fn>
void updateConfig(Fn&& fn) {
    std::lock_guard<std::mutex> lock(config_write_mutex);
    const std::string path = configPath();
    json j = json::object();
    {
        std::ifstream in(path);
        if (in) {
            j = json::parse(in, nullptr, false);
            if (!j.is_object() || in.bad()) {
                fprintf(stderr, "[Config] invalid configuration; original left untouched\n");
                return;
            }
        } else {
            std::error_code ec;
            if (fs::exists(path, ec) || ec) {
                fprintf(stderr, "[Config] cannot read existing configuration\n");
                return;
            }
        }
    }
    fn(j);
    if (!atomicWritePrivate(path, j.dump(2) + "\n"))
        fprintf(stderr, "[Config] failed to save configuration\n");
}

// stateMotions JSON -> map（条目格式 {"sleeping": ["Flick3", 1], ...}）
std::map<std::string, std::pair<std::string, int>> parseMotions(const json& j) {
    std::map<std::string, std::pair<std::string, int>> out;
    if (!j.is_object()) return out;
    for (auto it = j.begin(); it != j.end(); ++it) {
        const json& v = it.value();
        if (v.is_array() && v.size() >= 2 && v[0].is_string() && validInt(v[1]) && v[1].get<int>() >= 0)
            out[it.key()] = {v[0].get<std::string>(), v[1].get<int>()};
    }
    return out;
}

void collectModelFiles(const fs::path& dir, int depth,
                       std::vector<fs::path>& out) {
    std::error_code ec;
    if (!fs::is_directory(dir, ec)) return;
    for (const auto& entry : fs::directory_iterator(dir, ec)) {
        if (ec) break;
        const fs::path& p = entry.path();
        const std::string fn = p.filename().string();
        if (fs::is_regular_file(p, ec) &&
            fn.size() > 12 && fn.compare(fn.size() - 12, 12, ".model3.json") == 0) {
            out.push_back(p);
        } else if (fs::is_directory(p, ec) && depth > 0) {
            collectModelFiles(p, depth - 1, out);
        }
    }
}

} // namespace

UserConfig UserConfigStore::load() {
    UserConfig cfg;
    std::ifstream in(configPath());
    if (!in) return cfg;
    json j;
    try {
        in >> j;
    } catch (...) {
        return cfg;
    }
    if (!j.is_object()) return cfg;

    if (j.contains("flipHorizontal") && j["flipHorizontal"].is_boolean()) {
        cfg.has_flip = true;
        cfg.flip = j["flipHorizontal"].get<bool>();
    }
    if (j.contains("miniMode") && j["miniMode"].is_boolean()) {
        cfg.has_mini = true;
        cfg.mini = j["miniMode"].get<bool>();
    }
    if (j.contains("language") && j["language"].is_string())
        cfg.language = j["language"].get<std::string>();
    if (j.contains("modelUrl") && j["modelUrl"].is_string())
        cfg.model_url = j["modelUrl"].get<std::string>();
    if (j.contains("activeCharacterId") && j["activeCharacterId"].is_string())
        cfg.active_character_id = j["activeCharacterId"].get<std::string>();
    if (j.contains("deviceMode") && j["deviceMode"].is_string())
        cfg.device_mode = j["deviceMode"].get<std::string>();
    if (j.contains("secondaryCursorBlock") && j["secondaryCursorBlock"].is_boolean())
        cfg.secondary_cursor_block = j["secondaryCursorBlock"].get<bool>();
    if (j.contains("secondaryDisplayMode") && j["secondaryDisplayMode"].is_string()) {
        const auto mode = j["secondaryDisplayMode"].get<std::string>();
        if (mode == "usb" || mode == "windows") cfg.secondary_display_mode = mode;
    }
    if (auto displays = j.find("secondaryDisplays"); displays != j.end() && displays->is_object()) {
        for (auto it = displays->begin(); it != displays->end(); ++it) {
            if (!it->is_object()) continue;
            SecondaryDisplaySettings settings;
            if (auto placement = it->find("placement"); placement != it->end()) {
                if (*placement == "left") settings.placement = SecondaryPlacement::Left;
                if (*placement == "right") settings.placement = SecondaryPlacement::Right;
            }
            if (auto show = it->find("showMetrics"); show != it->end() && show->is_boolean())
                settings.show_metrics = show->get<bool>();
            cfg.secondary_displays.emplace(it.key(), settings);
        }
    }
    if (j.contains("frameSource") && j["frameSource"].is_string())
        cfg.frame_source = j["frameSource"].get<std::string>();
    if (j.contains("frameFolder") && j["frameFolder"].is_string())
        cfg.frame_folder = j["frameFolder"].get<std::string>();
    if (j.contains("clockColor") && j["clockColor"].is_string())
        cfg.clock_color = j["clockColor"].get<std::string>();
    if (j.contains("characterColors") && j["characterColors"].is_object()) {
        for (auto it = j["characterColors"].begin();
             it != j["characterColors"].end(); ++it)
            if (it.value().is_string())
                cfg.character_colors[it.key()] = it.value().get<std::string>();
    }
    if (j.contains("deviceBrightness") && validInt(j["deviceBrightness"]))
        cfg.device_brightness =
            std::clamp(j["deviceBrightness"].get<int>(), 10, 100);
    if (j.contains("deviceVolume") && validInt(j["deviceVolume"]))
        cfg.device_volume = std::clamp(j["deviceVolume"].get<int>(), 0, 100);
    if (j.contains("deviceRepo") && j["deviceRepo"].is_string())
        cfg.device_repo = j["deviceRepo"].get<std::string>();
    if (j.contains("soundMute") && j["soundMute"].is_boolean())
        cfg.sound_mute = j["soundMute"].get<bool>();
    if (j.contains("pcAudioOutput") && j["pcAudioOutput"].is_string())
        cfg.pc_audio_output = j["pcAudioOutput"].get<std::string>();
    if (j.contains("pcAudioVolume") && validInt(j["pcAudioVolume"]))
        cfg.pc_audio_volume = std::clamp(j["pcAudioVolume"].get<int>(), 0, 100);
    if (j.contains("stateAudio") && j["stateAudio"].is_object()) {
        for (auto kit = j["stateAudio"].begin(); kit != j["stateAudio"].end();
             ++kit) {
            if (!kit.value().is_object()) continue;
            for (auto sit = kit.value().begin(); sit != kit.value().end(); ++sit)
                if (sit.value().is_string())
                    cfg.state_audio[kit.key()][sit.key()] =
                        sit.value().get<std::string>();
        }
    }
    if (j.contains("stateAudioMuted") && j["stateAudioMuted"].is_object()) {
        for (auto it = j["stateAudioMuted"].begin(); it != j["stateAudioMuted"].end();
             ++it)
            if (it.value().is_boolean())
                cfg.state_audio_muted[it.key()] = it.value().get<bool>();
    }
    if (j.contains("screenRotation") && validInt(j["screenRotation"])) {
        const int rotation = j["screenRotation"].get<int>();
        if (rotation == 0 || rotation == 90 || rotation == 180 || rotation == 270)
            cfg.screen_rotation = rotation;
    }
    if (j.contains("cloudServer") && j["cloudServer"].is_string())
        cfg.cloud_server = j["cloudServer"].get<std::string>();
    if (j.contains("cloudToken") && j["cloudToken"].is_string())
        cfg.cloud_token = j["cloudToken"].get<std::string>();
    if (j.contains("cloudUsername") && j["cloudUsername"].is_string())
        cfg.cloud_username = j["cloudUsername"].get<std::string>();
    if (j.contains("stateMotions") && j["stateMotions"].is_object()) {
        for (auto it = j["stateMotions"].begin(); it != j["stateMotions"].end(); ++it)
            cfg.state_motions[it.key()] = parseMotions(it.value());
    }
    if (j.contains("monitor") && j["monitor"].is_object()) {
        const json& m = j["monitor"];
        auto b = [&](const char* k, bool dflt) {
            return m.contains(k) && m[k].is_boolean() ? m[k].get<bool>() : dflt;
        };
        cfg.monitor_enabled = b("enabled", true);
        cfg.monitor_collapsed = b("collapsed", false);
        cfg.monitor_show_cpu = b("showCpu", true);
        cfg.monitor_show_ram = b("showRam", true);
        cfg.monitor_show_gpu = b("showGpu", true);
        cfg.monitor_show_net = b("showNet", true);
        cfg.monitor_show_self = b("showSelf", true);
        cfg.monitor_show_projects = b("showProjectList", true);
    }
    if (j.contains("windowPosition") && j["windowPosition"].is_object()) {
        const json& wp = j["windowPosition"];
        if (wp.contains("x") && validInt(wp["x"]) &&
            wp.contains("y") && validInt(wp["y"])) {
            cfg.has_window_pos = true;
            cfg.win_x = wp["x"].get<int>();
            cfg.win_y = wp["y"].get<int>();
        }
    }
    if (j.contains("customCharacters") && j["customCharacters"].is_array()) {
        for (const auto& c : j["customCharacters"]) {
            if (!c.is_object() || !c.contains("id") || !c["id"].is_string() ||
                !c.contains("name") || !c["name"].is_string()) continue;
            CustomCharacter ch;
            ch.id = c["id"].get<std::string>();
            ch.name = c["name"].get<std::string>();
            auto field = [&](const char* k, std::string& out) {
                if (c.contains(k) && c[k].is_string()) out = c[k].get<std::string>();
            };
            field("sleeping", ch.sleeping);
            field("working", ch.working);
            field("alert", ch.alert);
            cfg.custom_characters.push_back(std::move(ch));
        }
    }
    return cfg;
}

void UserConfigStore::saveFlip(bool flip) {
    updateConfig([&](json& j) { j["flipHorizontal"] = flip; });
}

void UserConfigStore::saveMini(bool mini) {
    updateConfig([&](json& j) { j["miniMode"] = mini; });
}

void UserConfigStore::saveLanguage(const std::string& code) {
    updateConfig([&](json& j) { j["language"] = code; });
}

void UserConfigStore::saveActiveCharacter(const std::string& id) {
    updateConfig([&](json& j) { j["activeCharacterId"] = id; });
}

void UserConfigStore::saveStateMotion(const std::string& model_key,
                                      const std::string& state,
                                      const std::string& group, int index) {
    updateConfig([&](json& j) {
        if (!j.contains("stateMotions") || !j["stateMotions"].is_object())
            j["stateMotions"] = json::object();
        json& motions = j["stateMotions"];
        if (!motions.contains(model_key) || !motions[model_key].is_object())
            motions[model_key] = json::object();
        motions[model_key][state] = json::array({group, index});
    });
}

void UserConfigStore::saveMonitor(const UserConfig& cfg) {
    updateConfig([&](json& j) {
        j["monitor"] = {
            {"enabled", cfg.monitor_enabled},
            {"collapsed", cfg.monitor_collapsed},
            {"showCpu", cfg.monitor_show_cpu},
            {"showRam", cfg.monitor_show_ram},
            {"showGpu", cfg.monitor_show_gpu},
            {"showNet", cfg.monitor_show_net},
            {"showSelf", cfg.monitor_show_self},
            {"showProjectList", cfg.monitor_show_projects},
        };
    });
}

void UserConfigStore::saveWindowPos(int x, int y) {
    // 与 Rust 端 WindowPosition（camelCase）结构一致；后端读-改-写时
    // serde 会解析并保留该字段，双端共存无冲突
    updateConfig([&](json& j) {
        j["windowPosition"] = {{"x", x}, {"y", y}};
    });
}

void UserConfigStore::saveDeviceMode(const std::string& mode) {
    // 设备模式（single/multi/frame）；/api/status 每次轮询读文件下发
    updateConfig([&](json& j) { j["deviceMode"] = mode; });
}

void UserConfigStore::saveSecondaryCursorBlock(bool enabled) {
    updateConfig([&](json& config) { config["secondaryCursorBlock"] = enabled; });
}

void UserConfigStore::saveSecondaryDisplaySettings(const std::string& id, SecondaryDisplaySettings settings) {
    updateConfig([&](json& j) {
        auto& displays = j["secondaryDisplays"];
        if (!displays.is_object()) displays = json::object();
        const char* placement = settings.placement == SecondaryPlacement::Left ? "left" :
                                settings.placement == SecondaryPlacement::Right ? "right" : "auto";
        displays[id] = {{"placement", placement}, {"showMetrics", settings.show_metrics}};
    });
}

void UserConfigStore::saveSecondaryDisplayMode(const std::string& mode) {
    if (mode != "usb" && mode != "windows") return;
    updateConfig([&](json& config) { config["secondaryDisplayMode"] = mode; });
}

void UserConfigStore::saveFrameSource(const std::string& source) {
    // 相框播放源（motion=动作轮播 / folder=指定文件夹随机播放）
    updateConfig([&](json& j) { j["frameSource"] = source; });
}

void UserConfigStore::saveFrameFolder(const std::string& path) {
    // 照片文件夹绝对路径（仅 PC 本机 /api/frame/photo 使用，不下发）
    updateConfig([&](json& j) { j["frameFolder"] = path; });
}

void UserConfigStore::saveClockColor(const std::string& color) {
    // 时钟颜色（amber/ice/white/green/pink）；同上经 /api/status 下发
    updateConfig([&](json& j) { j["clockColor"] = color; });
}

void UserConfigStore::saveCharacterColor(const std::string& key,
                                         const std::string& color) {
    // 某角色的默认显示文字颜色；color 空串 = 清除该角色色（回退全局）
    if (key.empty()) return;
    updateConfig([&](json& j) {
        if (!j.contains("characterColors") || !j["characterColors"].is_object())
            j["characterColors"] = json::object();
        json& cc = j["characterColors"];
        if (color.empty())
            cc.erase(key);
        else
            cc[key] = color;
    });
}

void UserConfigStore::saveDeviceBrightness(int v) {
    // 屏幕亮度（10-100）；同上经 /api/status 下发
    updateConfig([&](json& j) { j["deviceBrightness"] = v; });
}

void UserConfigStore::saveDeviceVolume(int v) {
    // 设备端音量（软件缩放）；/api/status 每次轮询读文件下发
    updateConfig([&](json& j) { j["deviceVolume"] = v; });
}

void UserConfigStore::saveStateAudio(const std::string& key,
                                     const std::string& state,
                                     const std::string& file) {
    // 状态音频绑定；file 为空串 = 清除该状态条目（键结构同 stateMotions）
    updateConfig([&](json& j) {
        if (!j.contains("stateAudio") || !j["stateAudio"].is_object())
            j["stateAudio"] = json::object();
        json& root = j["stateAudio"];
        if (!root.contains(key) || !root[key].is_object())
            root[key] = json::object();
        if (file.empty())
            root[key].erase(state);
        else
            root[key][state] = file;
    });
}

void UserConfigStore::saveSoundMute(bool mute) {
    // 完全静音；/api/status 每次轮询读文件下发
    updateConfig([&](json& j) { j["soundMute"] = mute; });
}

void UserConfigStore::savePcAudioOutput(const std::string& id) {
    updateConfig([&](json& j) { j["pcAudioOutput"] = id; });
}

void UserConfigStore::savePcAudioVolume(int percent) {
    updateConfig([&](json& j) { j["pcAudioVolume"] = std::clamp(percent, 0, 100); });
}

void UserConfigStore::saveStateAudioMuted(const std::string& key,
                                          const std::string& state,
                                          bool muted) {
    // 按状态静音；复合键 "<key>:<状态>"，取消静音即移除条目
    updateConfig([&](json& j) {
        if (!j.contains("stateAudioMuted") || !j["stateAudioMuted"].is_object())
            j["stateAudioMuted"] = json::object();
        const std::string k = key + ":" + state;
        if (muted)
            j["stateAudioMuted"][k] = true;
        else
            j["stateAudioMuted"].erase(k);
    });
}

void UserConfigStore::saveScreenRotation(int deg) {
    // 屏幕旋转角（度：0/90/180/270）：设备端 rotation 0 直出，非 0 走
    // 逻辑 FBO + 纯旋转合成（UV 已修正去镜像），并按朝向选左/上下布局
    updateConfig([&](json& j) { j["screenRotation"] = deg; });
}

void UserConfigStore::saveCloudAccount(const std::string& server,
                                       const std::string& token,
                                       const std::string& username) {
    // 云端账户：server 始终保留（登录弹窗回填 + 断线后仍知道连哪）；
    // token/username 成对写（token 空 = 注销，两者都清）
    updateConfig([&](json& j) {
        j["cloudServer"] = server;
        if (token.empty()) {
            j.erase("cloudToken");
            j.erase("cloudUsername");
        } else {
            j["cloudToken"] = token;
            j["cloudUsername"] = username;
        }
    });
}

std::map<std::string, std::string> UserConfigStore::loadPairedDevices() {
    // 已配对设备表 { device_id: token }（PC 端启动时载入，重启免重配）
    std::map<std::string, std::string> out;
    std::ifstream in(configPath());
    if (!in) return out;
    json j;
    try {
        in >> j;
    } catch (...) {
        return out;
    }
    if (!j.is_object()) return out;
    if (auto it = j.find("pairedDevices"); it != j.end() && it->is_object()) {
        for (auto p = it->begin(); p != it->end(); ++p)
            if (p.value().is_string())
                out[p.key()] = p.value().get<std::string>();
    }
    return out;
}

void UserConfigStore::savePairedDevices(
    const std::map<std::string, std::string>& devices) {
    // 整体覆写 pairedDevices（读-改-写保留其余字段）
    updateConfig([&](json& j) {
        json obj = json::object();
        for (const auto& kv : devices) obj[kv.first] = kv.second;
        j["pairedDevices"] = std::move(obj);
    });
}

std::pair<std::string, std::string> UserConfigStore::loadPendingDeviceCmd() {
    // 挂起的设备指令 { deviceId, id }（PC 重启不丢：设备上线轮询时下发）
    std::pair<std::string, std::string> out;
    std::ifstream in(configPath());
    if (!in) return out;
    json j;
    try {
        in >> j;
    } catch (...) {
        return out;
    }
    if (!j.is_object()) return out;
    if (auto it = j.find("pendingDeviceCmd");
        it != j.end() && it->is_object()) {
        if (auto d = it->find("deviceId"); d != it->end() && d->is_string())
            out.first = d->get<std::string>();
        if (auto i = it->find("id"); i != it->end() && i->is_string())
            out.second = i->get<std::string>();
    }
    return out;
}

void UserConfigStore::savePendingDeviceCmd(const std::string& deviceId,
                                           const std::string& cmdId) {
    // 空 deviceId = 清除挂起指令（擦掉字段）
    updateConfig([&](json& j) {
        if (deviceId.empty() || cmdId.empty()) {
            j.erase("pendingDeviceCmd");
            return;
        }
        j["pendingDeviceCmd"] = json{{"deviceId", deviceId}, {"id", cmdId}};
    });
}

void UserConfigStore::saveCustomCharacters(const UserConfig& cfg) {
    // 设备端从 PC 下载新自定义形象后整体覆写该数组（camelCase 同 1.x serde）
    updateConfig([&](json& j) {
        json arr = json::array();
        for (const auto& c : cfg.custom_characters) {
            arr.push_back({{"id", c.id},
                           {"name", c.name},
                           {"sleeping", c.sleeping},
                           {"working", c.working},
                           {"alert", c.alert}});
        }
        j["customCharacters"] = std::move(arr);
    });
}

std::string UserConfigStore::userModelsDir() {
    const std::string home = homeDir();
    return home.empty() ? std::string("live2d") : home + "/.dutyon/live2d";
}

std::string UserConfigStore::animationsDir() {
    const std::string home = homeDir();
    return home.empty() ? std::string("animations") : home + "/.dutyon/animations";
}

std::string UserConfigStore::thumbnailsDir() {
    const std::string home = homeDir();
    return home.empty() ? std::string("thumbnails") : home + "/.dutyon/thumbnails";
}

std::string UserConfigStore::thumbnailPathFor(const std::string& model_name) {
    // 文件名安全化（1.x models.rs thumbnail_path：is_alphanumeric 或 '-' 保留，
    // 其余替换 '_'；ASCII 外的字节按字母数字处理以贴近 Rust 的 Unicode 语义）
    std::string safe;
    safe.reserve(model_name.size());
    for (const char c : model_name) {
        const bool keep = (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
                          (c >= '0' && c <= '9') || c == '-' ||
                          (unsigned char)c >= 0x80;
        safe += keep ? c : '_';
    }
    if (safe.empty()) return std::string();
    return thumbnailsDir() + "/" + safe + ".png";
}

std::string UserConfigStore::thumbnailFor(const std::string& model_name) {
    const std::string path = thumbnailPathFor(model_name);
    if (path.empty()) return std::string();
    std::error_code ec;
    return fs::is_regular_file(path, ec) ? path : std::string();
}

std::vector<ModelEntry> UserConfigStore::listModels(
    const std::vector<std::string>& builtin_roots) {
    std::vector<ModelEntry> out;

    // 内置模型：<root>/*.model3.json（1.x build.rs 只扫根层，键为
    // assets/live2d/<文件名>）
    for (const auto& root : builtin_roots) {
        std::error_code ec;
        const fs::path rd(root);
        if (!fs::is_directory(rd, ec)) continue;
        for (const auto& entry : fs::directory_iterator(rd, ec)) {
            const fs::path& p = entry.path();
            const std::string fn = p.filename().string();
            if (!fs::is_regular_file(p, ec)) continue;
            if (fn.size() <= 12 ||
                fn.compare(fn.size() - 12, 12, ".model3.json") != 0)
                continue;
            ModelEntry e;
            e.name = fn.substr(0, fn.size() - 12);
            e.dir = rd.generic_string();
            e.json = fn;
            e.key = "assets/live2d/" + fn;
            e.builtin = true;
            out.push_back(std::move(e));
        }
    }
    std::sort(out.begin(), out.end(),
              [](const ModelEntry& a, const ModelEntry& b) { return a.name < b.name; });

    // 用户模型：~/.dutyon/live2d 递归两层（同 1.x scan_user_models），
    // 键为后端 HTTP 路由 URL（http://127.0.0.1:17521/live2d/<相对路径>）
    std::vector<fs::path> files;
    const fs::path user_root(userModelsDir());
    collectModelFiles(user_root, 2, files);
    std::sort(files.begin(), files.end());
    for (const auto& p : files) {
        ModelEntry e;
        e.json = p.filename().string();
        e.name = e.json.substr(0, e.json.size() - 12);
        e.dir = p.parent_path().generic_string();
        std::string rel = fs::relative(p, user_root).generic_string();
        e.key = "http://127.0.0.1:17521/live2d/" + rel;
        e.builtin = false;
        out.push_back(std::move(e));
    }
    return out;
}

std::map<std::string, std::pair<std::string, int>> UserConfigStore::stateMotionsFor(
    const UserConfig& cfg, const std::string& model_key) {
    auto it = cfg.state_motions.find(model_key);
    if (it != cfg.state_motions.end() && !it->second.empty()) return it->second;
    auto dflt = cfg.state_motions.find("_default");
    if (dflt != cfg.state_motions.end()) return dflt->second;
    return {};
}

} // namespace dutyon
