"""Verify the packaged encoder over its production loopback interface."""

import io
import json
import math
import os
from pathlib import Path
import subprocess
import sys
import time
from urllib.error import URLError
from urllib.request import Request, urlopen

from PIL import Image


def main() -> None:
    encoder = Path(os.environ.get("CATALOG_IMAGE_ENCODER_SCRIPT", "/app/catalog_image_encoder.py"))
    server = subprocess.Popen([sys.executable, str(encoder), "--serve"])
    try:
        deadline = time.monotonic() + 75
        base = "http://127.0.0.1:8765"
        while True:
            try:
                with urlopen(base + "/health", timeout=2) as response:
                    health = json.load(response)
                break
            except URLError:
                if server.poll() is not None or time.monotonic() >= deadline:
                    raise
                time.sleep(0.25)
        assert health["ready"] and health["dimension"] == 512

        image = io.BytesIO()
        Image.new("RGB", (64, 48), (255, 0, 0)).save(image, format="PNG")
        request = Request(base + "/embed", data=image.getvalue(), method="POST")
        with urlopen(request, timeout=20) as response:
            embedding = json.load(response)
        vector = embedding["vector"]
        assert embedding["model"] == health["model"] and embedding["revision"] == health["revision"]
        assert embedding["dimension"] == len(vector) == health["dimension"]
        assert math.isclose(sum(x * x for x in vector), 1, abs_tol=1e-5)
        print("Verified offline catalog encoder readiness and a normalized 512-value image embedding.")
    finally:
        if server.poll() is None:
            server.terminate()
        server.wait(timeout=10)


if __name__ == "__main__":
    main()
