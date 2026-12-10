#!/usr/bin/env python3
"""Execute maintained Source video_cover on synthetic frozen video originals."""

import argparse
import ast
import asyncio
import base64
import hashlib
import io
import json
import subprocess
import tempfile
from pathlib import Path

from PIL import Image

ROOT = Path(__file__).resolve().parents[1]
SOURCE = (
    ROOT.parent
    / "presentation-workshop/python/fpl_presentation/rendering/local/file_previews.py"
)
SOURCES = ROOT / "packages/go/apphost/mediarender/testdata/video-sources.json"
OUTPUT = ROOT / "packages/go/apphost/mediarender/testdata/video.json"


def source_functions(ffmpeg):
    tree = ast.parse(SOURCE.read_text())
    names = {"_run", "video_cover", "_cover", "_write"}
    module = ast.Module(
        [
            x
            for x in tree.body
            if isinstance(x, (ast.FunctionDef, ast.AsyncFunctionDef))
            and x.name in names
        ],
        type_ignores=[],
    )
    namespace = {"asyncio": asyncio, "Image": Image, "io": io, "Path": Path}
    exec(compile(ast.fix_missing_locations(module), str(SOURCE), "exec"), namespace)
    original = namespace["_run"]
    calls = []

    async def controlled(*args, timeout=30):
        assert args[0] == "ffmpeg"
        calls.append(list(args[1:]))
        return await original(str(ffmpeg), *args[1:], timeout=timeout)

    namespace["_run"] = controlled
    return namespace, calls


def generate_inputs(ffmpeg):
    inputs = []
    with tempfile.TemporaryDirectory(prefix="fpl-video-oracle-") as directory:
        directory = Path(directory)
        for extension in ["mp4", "mov", "webm", "mkv"]:
            for duration in ["short", "long"]:
                output = directory / f"{duration}.{extension}"
                command = [
                    str(ffmpeg),
                    "-hide_banner",
                    "-loglevel",
                    "error",
                    "-nostdin",
                    "-y",
                ]
                if duration == "short":
                    command += ["-f", "lavfi", "-i", "color=c=red:s=160x90:r=10:d=0.3"]
                else:
                    command += [
                        "-f",
                        "lavfi",
                        "-i",
                        "color=c=red:s=160x90:r=10:d=0.5",
                        "-f",
                        "lavfi",
                        "-i",
                        "color=c=blue:s=160x90:r=10:d=1.5",
                        "-filter_complex",
                        "[0:v][1:v]concat=n=2:v=1:a=0,format=yuv420p",
                    ]
                command += ["-an", "-threads", "1"]
                if extension in ["mp4", "mov"]:
                    command += [
                        "-c:v",
                        "libx264",
                        "-preset",
                        "ultrafast",
                        "-crf",
                        "18",
                        "-pix_fmt",
                        "yuv420p",
                        "-movflags",
                        "+faststart",
                    ]
                elif extension == "webm":
                    command += [
                        "-c:v",
                        "libvpx-vp9",
                        "-deadline",
                        "realtime",
                        "-cpu-used",
                        "8",
                        "-crf",
                        "20",
                        "-b:v",
                        "0",
                        "-pix_fmt",
                        "yuv420p",
                    ]
                else:
                    command += ["-c:v", "ffv1", "-level", "3"]
                command += [str(output)]
                subprocess.run(command, check=True, capture_output=True)
                data = output.read_bytes()
                inputs.append(
                    {
                        "case": f"{extension}-{duration}",
                        "extension": extension,
                        "original": base64.b64encode(data).decode(),
                        "sha256": hashlib.sha256(data).hexdigest(),
                    }
                )
    return {
        "ffmpeg_version": subprocess.check_output(
            [str(ffmpeg), "-version"], text=True
        ).splitlines()[0],
        "inputs": inputs,
    }


async def vectors(ffmpeg, source_inputs):
    namespace, calls = source_functions(ffmpeg)
    results = []
    with tempfile.TemporaryDirectory(prefix="fpl-video-source-") as directory:
        directory = Path(directory)
        for item in source_inputs["inputs"]:
            source = directory / ("source." + item["extension"])
            source.write_bytes(base64.b64decode(item["original"]))
            for size in [128, 320, 640, 1280]:
                target = directory / "output.webp"
                calls.clear()
                await namespace["video_cover"](source, target, size)
                data = target.read_bytes()
                with Image.open(io.BytesIO(data)) as image:
                    rgb = image.convert("RGBA")
                    pixel = list(rgb.getpixel((rgb.width // 2, rgb.height // 2)))
                    results.append(
                        {
                            "case": item["case"],
                            "size": size,
                            "sha256": hashlib.sha256(data).hexdigest(),
                            "width": image.width,
                            "height": image.height,
                            "pixel": pixel,
                            "positions": [
                                args[args.index("-ss") + 1] for args in calls
                            ],
                        }
                    )
    return {
        "source_revision": subprocess.check_output(
            ["git", "rev-parse", "HEAD"], cwd=SOURCE.parents[4], text=True
        ).strip(),
        "source_file": str(SOURCE.relative_to(SOURCE.parents[4])),
        "source_sha256": hashlib.sha256(SOURCE.read_bytes()).hexdigest(),
        "ffmpeg_version": subprocess.check_output(
            [str(ffmpeg), "-version"], text=True
        ).splitlines()[0],
        "pillow": Image.__version__,
        "vectors": results,
    }


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--ffmpeg", type=Path, required=True)
    parser.add_argument("--create-inputs", action="store_true")
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    if not args.ffmpeg.is_absolute():
        raise ValueError("explicit absolute ffmpeg required")
    if args.create_inputs:
        if SOURCES.exists():
            raise ValueError("do not overwrite frozen originals")
        SOURCES.write_text(
            json.dumps(generate_inputs(args.ffmpeg), ensure_ascii=False, indent=2)
            + "\n"
        )
    result = asyncio.run(vectors(args.ffmpeg, json.loads(SOURCES.read_text())))
    encoded = json.dumps(result, ensure_ascii=False, indent=2) + "\n"
    if args.check:
        actual = json.loads(OUTPUT.read_text())
        assert (
            result["source_sha256"] == actual["source_sha256"]
            and result["vectors"] == actual["vectors"]
            and result["ffmpeg_version"] == actual["ffmpeg_version"]
        )
        print(f"{len(result['vectors'])} Source video vectors match")
    else:
        OUTPUT.write_text(encoded)
        print(f"{len(result['vectors'])} Source video vectors written")


if __name__ == "__main__":
    main()
