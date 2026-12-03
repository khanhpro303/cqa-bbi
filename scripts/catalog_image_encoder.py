#!/usr/bin/env python3
"""Local CLIP image encoder for catalog retrieval.

Production uses the vision weights prepared at image build time. Only local
development and the model preparation step need a model download.
"""

from __future__ import annotations

import argparse
import base64
import io
import json
import os
import sys
import traceback
from collections import deque
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, HTTPServer
from ipaddress import ip_address
from pathlib import Path
from typing import Any

import torch
import torch.nn.functional as F
from PIL import Image, ImageOps, UnidentifiedImageError
from transformers import AutoImageProcessor, CLIPVisionModelWithProjection


MODEL_ID = "openai/clip-vit-base-patch32"
MODEL_REVISION = "3d74acf9a28c67741b2f4f2ea7635f0aaf6f0268"
MODEL_DIMENSION = 512
APPEARANCE_SIZE = 24
MAX_IMAGE_BYTES = int(os.environ.get("IMAGE_ENCODER_MAX_BYTES", str(20 * 1024 * 1024)))


def crop_screenshot_photo(image: Image.Image) -> Image.Image:
    """Find a large inset near-square photo panel on a neutral background."""
    preview = image.copy()
    preview.thumbnail((160, 160))
    width, height = preview.size
    mask = bytearray(
        int(min(pixel) >= 235 and max(pixel) - min(pixel) <= 12)
        for pixel in preview.get_flattened_data()
    )
    largest: tuple[int, tuple[int, int, int, int]] | None = None
    for start in range(len(mask)):
        if not mask[start]:
            continue
        mask[start] = 0
        pending = deque([start])
        left = right = start % width
        top = bottom = start // width
        area = 0
        while pending:
            index = pending.popleft()
            y, x = divmod(index, width)
            left, right = min(left, x), max(right, x)
            top, bottom = min(top, y), max(bottom, y)
            area += 1
            for nx, ny in ((x - 1, y), (x + 1, y), (x, y - 1), (x, y + 1)):
                if 0 <= nx < width and 0 <= ny < height:
                    neighbor = ny * width + nx
                    if mask[neighbor]:
                        mask[neighbor] = 0
                        pending.append(neighbor)
        panel_width, panel_height = right - left + 1, bottom - top + 1
        aspect = panel_width / panel_height
        coverage = panel_width * panel_height / (width * height)
        inset = 0 < left < right < width - 1 and 0 < top < bottom < height - 1
        if inset and 0.72 <= aspect <= 1.4 and 0.26 <= coverage <= 0.80:
            if largest is None or area > largest[0]:
                largest = (area, (left, top, right + 1, bottom + 1))
    if largest is None:
        return image
    left, top, right, bottom = largest[1]
    return image.crop((
        round(left * image.width / width), round(top * image.height / height),
        round(right * image.width / width), round(bottom * image.height / height),
    ))


def corner_background(image: Image.Image) -> tuple[int, int, int] | None:
    width, height = image.size
    size = max(2, min(width, height) // 12)
    boxes = (
        (0, 0, size, size), (width - size, 0, width, size),
        (0, height - size, size, height), (width - size, height - size, width, height),
    )
    colors = [image.crop(box).resize((1, 1), Image.Resampling.BOX).getpixel((0, 0)) for box in boxes]
    background = tuple(sorted(channel)[2] for channel in zip(*colors))
    if sum(color_distance(color, background) <= 28 for color in colors) < 3:
        return None
    return background


def color_distance(first: tuple[int, ...], second: tuple[int, ...]) -> int:
    return max(abs(a - b) for a, b in zip(first, second))


def largest_foreground_component(mask: bytearray, width: int, height: int) -> tuple[int, int, int, int, int]:
    largest = (0, 0, 0, 0, 0)
    for start in range(len(mask)):
        if not mask[start]:
            continue
        mask[start] = 0
        pending = deque([start])
        left = right = start % width
        top = bottom = start // width
        area = 0
        while pending:
            index = pending.popleft()
            y, x = divmod(index, width)
            left, right = min(left, x), max(right, x)
            top, bottom = min(top, y), max(bottom, y)
            area += 1
            for ny in range(max(y - 1, 0), min(y + 2, height)):
                for nx in range(max(x - 1, 0), min(x + 2, width)):
                    neighbor = ny * width + nx
                    if mask[neighbor]:
                        mask[neighbor] = 0
                        pending.append(neighbor)
        if area > largest[0]:
            largest = area, left, top, right + 1, bottom + 1
    return largest


def foreground_appearance(photo: Image.Image) -> str | None:
    """Describe isolated catalog renders without screen chrome or image padding."""
    preview = photo.copy()
    preview.thumbnail((192, 192))
    width, height = preview.size
    if min(width, height) < 12 or (background := corner_background(preview)) is None:
        return None
    mask = bytearray(
        color_distance(pixel, background) >= 42 for pixel in preview.get_flattened_data()
    )
    area, left, top, right, bottom = largest_foreground_component(mask, width, height)
    object_width = right - left
    object_height = bottom - top
    if not (
        0.09 * width * height <= area <= 0.78 * width * height
        and 0 < left < right < width and 0 < top < bottom < height
        and area >= 0.25 * object_width * object_height
        and 0.4 <= object_width / object_height <= 2.5
    ):
        return None

    patch = preview.crop((left, top, right, bottom))
    patch.putdata([
        pixel if color_distance(pixel, background) >= 30 else (255, 255, 255)
        for pixel in patch.get_flattened_data()
    ])
    patch = patch.resize((APPEARANCE_SIZE, APPEARANCE_SIZE), Image.Resampling.LANCZOS)
    aspect = round(1_000 * object_width / object_height)
    return base64.b64encode(aspect.to_bytes(2, "big") + patch.tobytes()).decode("ascii")


class Encoder:
    def __init__(self) -> None:
        torch.set_num_threads(2)
        model_dir = os.environ.get("CATALOG_IMAGE_MODEL_DIR")
        model_source = model_dir or MODEL_ID
        options = {"local_files_only": True} if model_dir else {"revision": MODEL_REVISION}
        self.processor = AutoImageProcessor.from_pretrained(model_source, **options)
        self.model = CLIPVisionModelWithProjection.from_pretrained(
            model_source, use_safetensors=bool(model_dir), **options
        )
        self.model.eval()
        if self.model.config.projection_dim != MODEL_DIMENSION:
            raise RuntimeError("unexpected catalog image embedding dimension")

    def embed(self, image_bytes: bytes) -> dict[str, Any]:
        if not image_bytes:
            raise ValueError("empty image body")
        if len(image_bytes) > MAX_IMAGE_BYTES:
            raise ValueError(f"image exceeds {MAX_IMAGE_BYTES} bytes")

        try:
            with Image.open(io.BytesIO(image_bytes), formats=("JPEG", "PNG", "WEBP", "GIF")) as source:
                if source.width * source.height > 16_000_000:
                    raise ValueError("image exceeds 16 million pixels")
                image = ImageOps.exif_transpose(source).convert("RGB")
        except (UnidentifiedImageError, Image.DecompressionBombError, OSError) as exc:
            raise ValueError("body is not a supported image") from exc

        photo = crop_screenshot_photo(image)
        inputs = self.processor(images=photo, return_tensors="pt")
        with torch.inference_mode():
            features = self.model(**inputs).image_embeds
            normalized = F.normalize(features.float(), p=2, dim=-1)[0].cpu()

        vector = normalized.tolist()
        result = {
            "model": MODEL_ID,
            "revision": MODEL_REVISION,
            "dimension": len(vector),
            "l2_norm": float(torch.linalg.vector_norm(normalized)),
            "vector": vector,
        }
        if (appearance := foreground_appearance(photo)) is not None:
            result["appearance"] = appearance
        return result


class EmbedHandler(BaseHTTPRequestHandler):
    encoder: Encoder

    def setup(self) -> None:
        self.request.settimeout(5)
        super().setup()

    def do_GET(self) -> None:  # noqa: N802 - stdlib handler contract
        if self.path != "/health":
            self._send_json(HTTPStatus.NOT_FOUND, {"error": "use GET /health"})
            return
        self._send_json(HTTPStatus.OK, {
            "ready": True, "model": MODEL_ID, "revision": MODEL_REVISION, "dimension": MODEL_DIMENSION,
        })

    def do_POST(self) -> None:  # noqa: N802 - stdlib handler contract
        if self.path != "/embed":
            self._send_json(HTTPStatus.NOT_FOUND, {"error": "use POST /embed"})
            return

        try:
            length = int(self.headers.get("Content-Length", "0"))
        except ValueError:
            self._send_json(HTTPStatus.BAD_REQUEST, {"error": "invalid Content-Length"})
            return

        if length <= 0 or length > MAX_IMAGE_BYTES:
            self._send_json(
                HTTPStatus.REQUEST_ENTITY_TOO_LARGE,
                {"error": f"body must be 1..{MAX_IMAGE_BYTES} bytes"},
            )
            return

        try:
            result = self.encoder.embed(self.rfile.read(length))
        except ValueError as exc:
            self._send_json(HTTPStatus.BAD_REQUEST, {"error": str(exc)})
            return
        except Exception:
            traceback.print_exc()
            self._send_json(HTTPStatus.INTERNAL_SERVER_ERROR, {"error": "embedding failed"})
            return

        self._send_json(HTTPStatus.OK, result)

    def log_message(self, format: str, *args: Any) -> None:
        print(f"[{self.log_date_time_string()}] {format % args}", file=sys.stderr)

    def _send_json(self, status: HTTPStatus, payload: dict[str, Any]) -> None:
        body = json.dumps(payload, separators=(",", ":")).encode("utf-8")
        self.send_response(status.value)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="Generate normalized CLIP image embeddings")
    source = parser.add_mutually_exclusive_group()
    source.add_argument("image", nargs="?", type=Path, help="image file to embed")
    source.add_argument("--stdin", action="store_true", help="read raw image bytes from stdin")
    source.add_argument(
        "--batch",
        nargs="+",
        type=Path,
        metavar="IMAGE",
        help="embed files and emit one JSON object per line",
    )
    source.add_argument("--serve", action="store_true", help="serve POST /embed on localhost")
    source.add_argument("--prepare-model", type=Path, help="save the pinned image-only model locally")
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--port", type=int, default=8765)
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    if args.serve:
        address = ip_address(args.host)
        if address.version != 4 or not address.is_loopback:
            raise SystemExit("encoder must listen on a numeric IPv4 loopback address")
    encoder = Encoder()

    if args.prepare_model:
        encoder.processor.save_pretrained(args.prepare_model)
        encoder.model.save_pretrained(args.prepare_model)
        return 0

    if args.serve:
        EmbedHandler.encoder = encoder
        server = HTTPServer((args.host, args.port), EmbedHandler)
        print(f"local encoder ready at http://{args.host}:{args.port}/embed", file=sys.stderr)
        try:
            server.serve_forever()
        except KeyboardInterrupt:
            pass
        finally:
            server.server_close()
        return 0

    if args.batch:
        for image_path in args.batch:
            result = encoder.embed(image_path.read_bytes())
            result["path"] = str(image_path)
            json.dump(result, sys.stdout, separators=(",", ":"))
            sys.stdout.write("\n")
        return 0

    if args.stdin:
        image_bytes = sys.stdin.buffer.read(MAX_IMAGE_BYTES + 1)
    elif args.image:
        image_bytes = args.image.read_bytes()
    else:
        raise SystemExit("provide an image path, --stdin, --batch, or --serve")

    json.dump(encoder.embed(image_bytes), sys.stdout, separators=(",", ":"))
    sys.stdout.write("\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
