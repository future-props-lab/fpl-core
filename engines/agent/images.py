"""Bounded byte-only image processing; no account, SQL or filesystem inputs."""
import base64
import hashlib
import json
import logging
import sys
from io import BytesIO

sys.dont_write_bytecode = True
from PIL import Image, ImageOps, UnidentifiedImageError

logging.disable(logging.CRITICAL)
MAX_BYTES = 50 * 1024 * 1024
MAX_PIXELS = 40_000_000
PREVIEW_BYTES = 1024 * 1024
FORMATS = ("AVIF", "BMP", "GIF", "JPEG", "PNG", "TIFF", "WEBP")
INLINE = {"JPEG": "image/jpeg", "PNG": "image/png", "WEBP": "image/webp"}

class InvalidImage(Exception):
    pass

def process(request, data):
    inspect = request["operation"] == "inspect"
    formats = ("PNG", "JPEG", "WEBP") if inspect else FORMATS
    with Image.open(BytesIO(data), formats=formats) as image:
        width, height = image.size
        if width * height > MAX_PIXELS:
            raise InvalidImage()
        mime = Image.MIME[image.format]
        image.verify()
    with Image.open(BytesIO(data), formats=formats) as image:
        image.load()
        result = {"metadata": {"bytes": len(data), "sha256": hashlib.sha256(data).hexdigest(), "mime_type": mime, "width": width, "height": height}}
        if not inspect:
            preview_type = INLINE.get(image.format)
            preview = data
            if not preview_type or len(data) > PREVIEW_BYTES:
                image.thumbnail((1024, 1024), Image.Resampling.LANCZOS)
                frame = ImageOps.exif_transpose(image).convert("RGBA")
                background = Image.new("RGB", frame.size, "white")
                background.paste(frame, mask=frame.getchannel("A"))
                output = BytesIO()
                background.save(output, format="JPEG", quality=85)
                preview, preview_type = output.getvalue(), "image/jpeg"
            if len(preview) > PREVIEW_BYTES:
                raise InvalidImage()
            result["preview"] = {"type": "image", "data": base64.b64encode(preview).decode("ascii"), "mimeType": preview_type}
    return result

def main():
    request = json.loads(sys.stdin.buffer.readline(4097))
    if not isinstance(request, dict) or set(request) != {"schema_version", "operation", "bytes"} or request["schema_version"] != 1 or request["operation"] not in {"inspect", "preview"} or type(request["bytes"]) is not int or not 0 < request["bytes"] <= MAX_BYTES:
        raise ValueError("invalid image request")
    data = sys.stdin.buffer.read(request["bytes"] + 1)
    try:
        if len(data) != request["bytes"]:
            raise InvalidImage()
        result = process(request, data)
    except (InvalidImage, UnidentifiedImageError, OSError, ValueError, SyntaxError, Image.DecompressionBombError):
        code = "invalid_generated_image" if request["operation"] == "inspect" else "unsupported_file"
        print(json.dumps({"schema_version": 1, "error": code}))
        return
    print(json.dumps({"schema_version": 1, "result": result}))

if __name__ == "__main__":
    try:
        main()
    except Exception:
        print('{"schema_version":1,"error":"image_engine_unavailable"}')
        sys.exit(1)
