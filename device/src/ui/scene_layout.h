#pragma once

#include "ui/task_panel.h"

namespace dutyon {

// Real devices and the offline preview must reserve the same space for offline
// sessions and for the voice panel (including its zero-command wake prompt).
struct DeviceSceneLayout {
    TaskScreenLayout screen;
    float voice_height;
};

inline DeviceSceneLayout deviceSceneLayout(TaskPanel& panel, const std::string& mode,
        int w, int h, bool pc_ready, int sessions, int commands) {
    const float voice_height = mode == "voice" ? panel.voicePanelHeight(commands, w, h) : 0.f;
    return {panel.screenLayout(mode, w, h, pc_ready ? sessions : 0, voice_height), voice_height};
}

struct SecondarySceneLayout {
    SecondaryDisplayLayout display;
    TaskScreenLayout screen;
    bool header_metrics = false;
};

inline SecondarySceneLayout secondarySceneLayout(const TaskPanel& panel, const std::string& mode,
        int w, int h, SecondaryDisplaySettings settings, int sessions) {
    const auto display = secondaryDisplayLayout(w, h, settings);
    const bool header_metrics = settings.show_metrics && display.metrics == SecondaryMetrics::Hidden;
    return {display, panel.screenLayout(mode, display.pet.w, display.pet.h, sessions, 0.f,
                                        true, header_metrics), header_metrics};
}

} // namespace dutyon
