"""Offline regression for staged installation. Never calls SSH or systemctl."""
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import deploy_runtime as deploy


class Deployment(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.src = self.root / "source"
        self.live = self.root / "dutyon"
        self.binary = "device/build-cross/dutyon-pet"
        for rel in ([self.binary] + ["device/scripts/" + s for s in deploy.SCRIPTS]
                    + [deploy.SHADERS + "/" + f for f in ("VertShaderSrc.vert", "FragShaderSrc.frag")]
                    + ["frontend/assets/live2d/" + f for f in ("test.moc3", "test.png")]
                    + ["frontend/assets/device/" + f for f in ("font-noto-sc.otf", "prompt-usb.png",
                       "kws/pinyin.txt", "kws/silero_vad.onnx", "kws/sense-voice/tokens.txt")]
                    + ["frontend/assets/device/sounds/" + s + ".wav" for s in
                       ("attention", "mission_complete", "mission_start", "voice_ack", "voice_bye", "welcome")]):
            path = self.src / rel
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(b"fixture\r\n")
        (self.src / "frontend/assets/live2d/nico.model3.json").write_text(json.dumps(
            {"FileReferences": {"Moc": "test.moc3", "Textures": ["test.png"]}}))

    def install(self, restart=False):
        deploy.install(self.src, self.root, self.binary, "0123456789abcdef", restart)

    def test_first_install(self):
        self.install()
        self.assertEqual((self.live / "VERSION").read_text(), "0123456789abcdef")
        self.assertEqual((self.live / "wifi-common.sh").read_bytes(), b"fixture\n")

    def test_missing_texture_preserves_old(self):
        self.live.mkdir()
        (self.live / "VERSION").write_text("previous")
        (self.src / "frontend/assets/live2d/test.png").unlink()
        with self.assertRaises(ValueError):
            self.install()
        self.assertEqual((self.live / "VERSION").read_text(), "previous")
        self.assertFalse(list(self.root.glob(".dutyon-release-*")))

    def test_failed_restart_rolls_back_and_preserves_device_data(self):
        self.live.mkdir()
        (self.live / "VERSION").write_text("previous")
        (self.live / "local.cfg").write_text("keep")
        def exchange(a, b):
            temp = self.root / "swap"
            a.rename(temp)
            b.rename(a)
            temp.rename(b)
        versions = []
        def restart():
            self.assertEqual((self.live / "local.cfg").read_text(), "keep")
            versions.append((self.live / "VERSION").read_text())
            if len(versions) == 1:
                raise RuntimeError("simulated unhealthy service")
        with patch.object(deploy, "exchange", exchange), patch.object(deploy, "healthy_restart", restart):
            with self.assertRaisesRegex(RuntimeError, "unhealthy"):
                self.install(restart=True)
        self.assertEqual(versions, ["0123456789abcdef", "previous"])
        self.assertEqual((self.live / "VERSION").read_text(), "previous")
        self.assertFalse(list(self.root.glob(".dutyon-release-*")))


if __name__ == "__main__":
    unittest.main()
