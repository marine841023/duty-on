"""Local browser regression. Requires Go, Python Playwright, and its Chromium (or BROWSER_EXE)."""
import os
import socket
import subprocess
import tempfile
import time
from pathlib import Path
from urllib.request import urlopen

from playwright.sync_api import expect, sync_playwright


def check(origin):
    with sync_playwright() as pw:
        browser = pw.chromium.launch(executable_path=os.getenv("BROWSER_EXE"))
        page = browser.new_page()
        errors = []
        page.on("pageerror", lambda error: errors.append(str(error)))
        page.goto(origin)
        page.locator("#username").fill("browser_test")
        page.locator("#password").fill("local-test-password")
        page.locator("button[value=register]").click()
        page.locator(".char-ai").click()
        name = page.locator("[data-gen-step=identity] input").first
        expect(name).to_be_visible()
        expect(page.locator("#gen-workspace [data-gen-step]")).to_have_count(5)
        expect(page.locator(".gen-animation-editor")).to_have_count(3)
        expect(page.locator("details.gen-line[data-gen-action]")).to_have_count(4)
        name.fill("Regression pet")
        with page.expect_response(lambda r: "/api/generation/project?" in r.url and r.request.method == "PUT") as saved:
            page.locator("#gen-save").click()
        assert saved.value.ok, saved.value.status
        page.locator("#wiz-next").click()
        expect(page.locator("[data-gen-step=image]")).to_be_visible()
        expect(page.locator("#wiz-next")).to_be_disabled()
        page.locator("#gen-back").click()
        page.locator("#char-regen").click()
        expect(name).to_have_value("Regression pet")
        assert not errors, errors
        browser.close()


if __name__ == "__main__":
    server = Path(__file__).resolve().parents[1]
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp, "cloud.exe" if os.name == "nt" else "cloud")
        subprocess.run(["go", "build", "-o", binary, "."], cwd=server, check=True)
        with socket.socket() as s:
            s.bind(("127.0.0.1", 0))
            port = s.getsockname()[1]
        address = f"127.0.0.1:{port}"
        origin = "http://" + address
        process = subprocess.Popen([binary, "--addr", address, "--data", Path(tmp, "data")], cwd=tmp)
        try:
            for _ in range(100):
                if process.poll() is not None:
                    raise RuntimeError("isolated server exited")
                try:
                    with urlopen(origin + "/healthz", timeout=1) as res:
                        if res.status == 200:
                            break
                except OSError:
                    time.sleep(0.1)
            else:
                raise RuntimeError("isolated server not ready")
            check(origin)
            print("PASS: registration, character creation, wizard, draft persistence, and browser scripts")
        finally:
            process.terminate()
            process.wait(timeout=10)
