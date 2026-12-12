"""Prepare an entire release alongside the installation, then publish in one rename."""
import argparse
import ctypes
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

SCRIPTS = ("wifi-common.sh", "wifi-ap.sh", "wifi-client.sh", "wifi-off.sh", "arp-keepalive.sh")
SHADERS = "device/third_party/CubismNativeSdk/Framework/src/Rendering/OpenGL/Shaders/StandardES"


def file(path):
    if path.is_symlink() or not path.is_file() or not path.stat().st_size:
        raise ValueError(f"missing, empty or linked file: {path}")
    return path


def tree(src, dst):
    if src.is_symlink() or not src.is_dir():
        raise ValueError(f"missing or linked directory: {src}")
    for item in src.rglob("*"):
        if item.is_symlink() or not (item.is_dir() or item.is_file()):
            raise ValueError(f"unexpected entry: {item}")
    shutil.copytree(src, dst)


def preserve(old, new):
    """Copy device-only entries, never follow a link while merging two trees."""
    if old.is_symlink() or not old.is_dir():
        raise ValueError(f"expected installed directory: {old}")
    for item in old.iterdir():
        dst = new / item.name
        if not os.path.lexists(dst):
            if item.is_symlink():
                dst.symlink_to(os.readlink(item))
            elif item.is_dir():
                shutil.copytree(item, dst, symlinks=True)
            else:
                shutil.copy2(item, dst)
        elif dst.is_dir() and not dst.is_symlink() and dst.name in ("assets", "kws", "sense-voice"):
            preserve(item, dst)


def prepare(src, image, live, binary, version):
    assets = image / "assets"
    assets.mkdir()
    shutil.copyfile(file(src / binary), image / "dutyon-pet")
    (image / "dutyon-pet").chmod(0o755)
    for name in SCRIPTS:
        script = image / name
        script.write_bytes(file(src / "device/scripts" / name).read_bytes().replace(b"\r\n", b"\n"))
        script.chmod(0o755)
    tree(src / SHADERS, image / "FrameworkShaders")
    for name in ("VertShaderSrc.vert", "FragShaderSrc.frag"):
        file(image / "FrameworkShaders" / name)
    models = assets / "live2d"
    tree(src / "frontend/assets/live2d", models)
    file(models / "nico.model3.json")
    for manifest in models.glob("*.model3.json"):
        refs = json.loads(file(manifest).read_text(encoding="utf-8-sig"))["FileReferences"]
        if not refs["Textures"]:
            raise ValueError(f"missing textures: {manifest}")
        for ref in (refs["Moc"], *refs["Textures"]):
            path = (models / ref).resolve()
            if models.resolve() not in path.parents:
                raise ValueError(f"invalid reference: {manifest}")
            file(path)
    device = src / "frontend/assets/device"
    for name in ("font-noto-sc.otf", "prompt-usb.png"):
        shutil.copyfile(file(device / name), assets / name)
    tree(device / "sounds", assets / "sounds")
    for name in ("attention", "mission_complete", "mission_start", "voice_ack", "voice_bye", "welcome"):
        file(assets / "sounds" / (name + ".wav"))
    tree(device / "kws", assets / "kws")
    for name in ("pinyin.txt", "silero_vad.onnx", "sense-voice/tokens.txt"):
        file(assets / "kws" / name)
    if (assets / "kws/asr-offline").exists():
        file(assets / "kws/asr-offline").chmod(0o755)
    (image / "VERSION").write_text(version, encoding="ascii")
    if os.path.lexists(live):
        preserve(live, image)
    image.chmod(0o755)


def exchange(a, b):
    # Both names already exist on the same filesystem. No two-rename gap, even
    # on the first upgrade from a legacy nonempty /opt/dutyon directory.
    libc = ctypes.CDLL(None, use_errno=True)
    if libc.renameat2(-100, os.fsencode(a), -100, os.fsencode(b), 2) != 0:
        err = ctypes.get_errno()
        raise OSError(err, os.strerror(err), str(b))


def healthy_restart():
    subprocess.run(["systemctl", "restart", "dutyon.service"], check=True)
    time.sleep(2)
    subprocess.run(["systemctl", "is-active", "--quiet", "dutyon.service"], check=True)


def install(src, parent, binary, version, restart):
    if not re.fullmatch(r"[0-9a-f]{16}|unknown", version):
        raise ValueError("invalid source version")
    live = parent / "dutyon"
    stage = Path(tempfile.mkdtemp(prefix=".dutyon-release-", dir=parent))
    # Keep the stage on any ambiguous switch/rollback error. Never delete the
    # last known-good release just because the health check or rollback failed.
    cleanup = True
    try:
        prepare(src, stage, live, binary, version)
        existed = live.exists()
        cleanup = False
        if existed:
            exchange(stage, live)
        else:
            stage.rename(live)
        if restart:
            try:
                healthy_restart()
            except BaseException:
                if existed:
                    exchange(stage, live)
                    healthy_restart()
                else:
                    subprocess.run(["systemctl", "stop", "dutyon.service"], check=True)
                    live.rename(stage)
                cleanup = True
                raise
        cleanup = True
    finally:
        if stage.exists():
            if cleanup:
                shutil.rmtree(stage)
            else:
                print(f"Inspect retained release: {stage}", file=sys.stderr)


def main():
    import fcntl  # device: Linux
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", type=Path, default=Path("/opt/dutyon-src"))
    parser.add_argument("--binary", choices=("device/build/dutyon-pet", "device/build-cross/dutyon-pet"),
                        default="device/build/dutyon-pet")
    parser.add_argument("--version", default="unknown")
    parser.add_argument("--restart", action="store_true")
    args = parser.parse_args()
    parent = Path("/opt")
    with (parent / ".dutyon-deploy.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        Path("/run/dutyon").mkdir(exist_ok=True)
        install(args.source, parent, args.binary, args.version, args.restart)
    print("== DEPLOY DONE ==")


if __name__ == "__main__":
    main()
