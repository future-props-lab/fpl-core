"""Freeze actual legacy raster behavior using synthetic inputs, never business files."""

import argparse
import ast
import base64
import hashlib
import io
import json
import os
import subprocess
import tempfile
from pathlib import Path
from uuid import uuid4

from PIL import Image, ImageOps, UnidentifiedImageError


class RasterPreviewError(ValueError):
    def __init__(self, message, *, code="thumbnail_unsupported"):
        super().__init__(message)
        self.code = code


def extract(source_root):
    relative = "python/fpl_presentation/runtime/files/raster.py"
    source = (source_root / relative).read_bytes()
    node = next(
        n
        for n in ast.parse(source).body
        if isinstance(n, ast.FunctionDef) and n.name == "_render"
    )
    namespace = {
        "Image": Image,
        "ImageOps": ImageOps,
        "UnidentifiedImageError": UnidentifiedImageError,
        "RasterPreviewError": RasterPreviewError,
        "Path": Path,
        "os": os,
        "uuid4": uuid4,
    }
    exec(compile(ast.Module(body=[node], type_ignores=[]), relative, "exec"), namespace)  # noqa: S102 -- execute the explicitly selected local Source oracle
    vectors = []
    cases = [
        ("wide-alpha", "PNG", (800, 200), "RGBA", (12, 34, 56, 128), None),
        ("small-no-enlarge", "PNG", (40, 20), "RGB", (12, 34, 56), None),
        ("exif-rotate", "JPEG", (400, 100), "RGB", (123, 22, 45), 6),
        ("animated-first", "GIF", (300, 150), "RGB", (12, 34, 56), None),
    ]
    with tempfile.TemporaryDirectory(prefix="fpl-raster-oracle-") as directory:
        root = Path(directory)
        for name, fmt, dimensions, mode, color, orientation in cases:
            source_path = root / (name + "." + fmt.lower())
            original = io.BytesIO()
            with Image.new(mode, dimensions, color) as image:
                if fmt == "GIF":
                    with Image.new("RGB", dimensions, (240, 10, 20)) as second:
                        image.save(
                            original,
                            format=fmt,
                            save_all=True,
                            append_images=[second],
                            duration=100,
                            loop=0,
                        )
                elif orientation:
                    exif = Image.Exif()
                    exif[274] = orientation
                    image.save(original, format=fmt, exif=exif)
                else:
                    image.save(original, format=fmt)
            data = original.getvalue()
            source_path.write_bytes(data)
            for size in (128, 320, 640, 1280):
                target = root / (name + str(size) + ".webp")
                namespace["_render"](source_path, target, size)
                with Image.open(target) as image:
                    vectors.append(
                        {
                            "case": name,
                            "size": size,
                            "original": base64.b64encode(data).decode("ascii"),
                            "width": image.width,
                            "height": image.height,
                            "sha256": hashlib.sha256(target.read_bytes()).hexdigest(),
                        }
                    )
    revision = subprocess.check_output(
        ["git", "rev-parse", "HEAD"], cwd=source_root, text=True
    ).strip()
    return {
        "source_revision": revision,
        "source_file": relative,
        "source_sha256": hashlib.sha256(source).hexdigest(),
        "pillow": Image.__version__,
        "vectors": vectors,
    }


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--source-root", type=Path, required=True)
    p.add_argument("--output", type=Path, required=True)
    p.add_argument("--check", action="store_true")
    args = p.parse_args()
    raw = (
        json.dumps(extract(args.source_root.resolve()), ensure_ascii=False, indent=2)
        + "\n"
    ).encode()
    if args.check:
        if args.output.read_bytes() != raw:
            raise SystemExit("Raster Source fixtures drifted")
    else:
        args.output.parent.mkdir(parents=True, exist_ok=True)
        args.output.write_bytes(raw)


if __name__ == "__main__":
    main()
