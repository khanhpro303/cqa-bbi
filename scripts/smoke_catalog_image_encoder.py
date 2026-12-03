"""Verify the packaged encoder over its production loopback interface."""

import base64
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

from PIL import Image, ImageDraw


def embed_image(base: str, picture: Image.Image) -> dict:
    image = io.BytesIO()
    picture.save(image, format="PNG")
    request = Request(base + "/embed", data=image.getvalue(), method="POST")
    with urlopen(request, timeout=20) as response:
        return json.load(response)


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

        picture = Image.new("RGB", (64, 48), "white")
        ImageDraw.Draw(picture).rectangle((16, 10, 48, 37), fill=(0, 80, 120))
        embedding = embed_image(base, picture)
        vector = embedding["vector"]
        assert embedding["model"] == health["model"] and embedding["revision"] == health["revision"]
        assert embedding["dimension"] == len(vector) == health["dimension"]
        assert math.isclose(sum(x * x for x in vector), 1, abs_tol=1e-5)
        packed = base64.b64decode(embedding["appearance"], validate=True)
        assert len(packed) == 2 + 24 * 24 * 3
        assert int.from_bytes(packed[:2], "big") == round(1_000 * 33 / 28)
        assert "appearance" not in embed_image(base, Image.new("RGB", (64, 48), "white"))
        print("Verified offline encoder readiness, normalized image embeddings and the optional appearance signature.")
    finally:
        if server.poll() is None:
            server.terminate()
        server.wait(timeout=10)


if __name__ == "__main__":
    main()
