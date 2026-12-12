#pragma once

#include "render/live2d_renderer.h"

namespace dutyon::app {

// Construct after the platform window and before any renderer that uses Cubism.
class CubismSession {
public:
    CubismSession() : ready_(Live2DRenderer::frameworkInit()) {}
    ~CubismSession() { if (ready_) Live2DRenderer::frameworkDispose(); }
    CubismSession(const CubismSession&) = delete;
    CubismSession& operator=(const CubismSession&) = delete;
    bool ready() const { return ready_; }

private:
    bool ready_;
};

} // namespace dutyon::app
