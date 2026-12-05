"""Bounded raster derivations/PNG video-cover encoding; no tool or network input."""

import base64
import hashlib
import io
import json
import logging
import sys

try:
    from PIL import Image, ImageOps, UnidentifiedImageError, features
except ImportError:
    Image = ImageOps = features = None
    UnidentifiedImageError = OSError

DecompressionBombError = (
    Image.DecompressionBombError if Image is not None else ValueError
)

logging.disable(logging.CRITICAL)
MAX_BYTES = 256 * 1024 * 1024
MAX_PIXELS = 40_000_000
MAX_OUTPUT = 16 * 1024 * 1024
SIZES = (128, 320, 640, 1280)
FORMATS = ("PNG", "JPEG", "GIF", "WEBP", "AVIF")


def render(data, size):
    if Image is None or not features.check("webp"):
        return {"error": "media_engine_unavailable"}
    # Keep the original Source raster sequence: first frame, thumbnail, EXIF,
    # RGBA then WebP. In particular an already small image is never enlarged.
    with Image.open(io.BytesIO(data), formats=FORMATS) as image:
        if image.width * image.height > MAX_PIXELS:
            return {"error": "thumbnail_too_large"}
        image.seek(0)
        image.thumbnail((size, size), Image.Resampling.LANCZOS)
        frame = ImageOps.exif_transpose(image).convert("RGBA")
        output = io.BytesIO()
        frame.save(output, format="WEBP", quality=76, method=4)
        content = output.getvalue()
        if len(content) > MAX_OUTPUT:
            return {"error": "thumbnail_unsupported"}
        return {
            "content": base64.b64encode(content).decode("ascii"),
            "width": frame.width,
            "height": frame.height,
            "sha256": hashlib.sha256(data).hexdigest(),
        }


def encode_video_cover(data, size):
    if Image is None or not features.check("webp"):
        return {"error": "media_engine_unavailable"}
    # Source _cover: PNG pixels selected by FFmpeg, WebP quality 80. Do not
    # apply the raster resize/EXIF/RGBA/quality76 sequence to a video poster.
    with Image.open(io.BytesIO(data), formats=("PNG",)) as image:
        if (
            image.width < 1
            or image.height < 1
            or image.width > size
            or image.height > size
        ):
            return {"error": "preview_failed"}
        output = io.BytesIO()
        image.save(output, format="WEBP", quality=80)
        content = output.getvalue()
        if len(content) > MAX_OUTPUT:
            return {"error": "preview_failed"}
        return {
            "content": base64.b64encode(content).decode("ascii"),
            "width": image.width,
            "height": image.height,
            "sha256": hashlib.sha256(data).hexdigest(),
        }


def unique_object(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError("duplicate media field")
        result[key] = value
    return result


def main():
    header = sys.stdin.buffer.readline(1025)
    if len(header) > 1024 or not header.endswith(b"\n"):
        raise ValueError("invalid media request")
    request = json.loads(header, object_pairs_hook=unique_object)
    if (
        not isinstance(request, dict)
        or set(request) != {"schema_version", "operation", "bytes", "size"}
        or type(request["schema_version"]) is not int
        or request["schema_version"] != 1
        or request["operation"] not in {"thumbnail", "video_cover"}
        or type(request["bytes"]) is not int
        or not 0 < request["bytes"] <= MAX_BYTES
        or type(request["size"]) is not int
        or request["size"] not in SIZES
    ):
        raise ValueError("invalid media request")
    data = sys.stdin.buffer.read(request["bytes"] + 1)
    try:
        if len(data) != request["bytes"]:
            raise ValueError("invalid media input")
        result = (
            render if request["operation"] == "thumbnail" else encode_video_cover
        )(data, request["size"])
    except (
        UnidentifiedImageError,
        OSError,
        ValueError,
        SyntaxError,
        DecompressionBombError,
    ):
        result = {
            "error": "thumbnail_unsupported"
            if request["operation"] == "thumbnail"
            else "preview_failed"
        }
    print(json.dumps({"schema_version": 1, **result}, separators=(",", ":")))


if __name__ == "__main__":
    main()
