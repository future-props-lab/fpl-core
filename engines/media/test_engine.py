"""Real image and strict byte-protocol checks, with synthetic files only."""

import base64
import io
import json
import struct
import subprocess
import sys
import unittest
import zlib
from pathlib import Path

import engine
from PIL import Image, UnidentifiedImageError


class MediaEngineTests(unittest.TestCase):
    def call(self, header, data=b""):
        return subprocess.run(
            [sys.executable, "-I", "-B", str(Path(engine.__file__).resolve())],
            input=header + data,
            capture_output=True,
            timeout=5,
            check=False,
        )

    def test_strict_header_and_exact_input_length(self):
        with Image.new("RGB", (12, 4), (12, 34, 56)) as image:
            output = io.BytesIO()
            image.save(output, format="PNG")
        data = output.getvalue()
        request = {
            "schema_version": 1,
            "operation": "thumbnail",
            "bytes": len(data),
            "size": 128,
        }
        run = self.call(json.dumps(request).encode() + b"\n", data)
        self.assertEqual(run.returncode, 0)
        result = json.loads(run.stdout)
        self.assertEqual((result["width"], result["height"]), (12, 4))
        with Image.open(io.BytesIO(base64.b64decode(result["content"]))) as image:
            self.assertEqual(image.size, (12, 4))
        for field, value in [
            ("schema_version", True),
            ("bytes", True),
            ("size", True),
            ("size", 256),
            ("path", "/private/not-read"),
            ("operation", "crop"),
        ]:
            with self.subTest(field=field, value=value):
                malformed = {**request, field: value}
                run = self.call(json.dumps(malformed).encode() + b"\n", data)
                self.assertNotEqual(run.returncode, 0)
                self.assertEqual(run.stdout, b"")
        for input_data in (data[:-1], data + b"trailing"):
            run = self.call(json.dumps(request).encode() + b"\n", input_data)
            self.assertEqual(json.loads(run.stdout)["error"], "thumbnail_unsupported")
        self.assertNotEqual(self.call(b"x" * 1025 + b"\n").returncode, 0)
        duplicate = (
            b'{"schema_version":1,"schema_version":1,'
            b'"operation":"thumbnail","bytes":1,"size":128}\n'
        )
        self.assertNotEqual(self.call(duplicate, b"x").returncode, 0)

    def test_webp_and_avif_keep_orientation_and_alpha_when_scaled(self):
        # The original left/right bands become top/bottom after orientation 6.
        exif = Image.Exif()
        exif[274] = 6
        for fmt in ("WEBP", "AVIF"):
            with self.subTest(fmt=fmt):
                original = io.BytesIO()
                with Image.new("RGBA", (320, 80), (230, 15, 20, 255)) as image:
                    image.paste((5, 10, 200, 64), (160, 0, 320, 80))
                    image.save(original, format=fmt, exif=exif)
                result = engine.render(original.getvalue(), 128)
                self.assertEqual((result["width"], result["height"]), (32, 128))
                with Image.open(io.BytesIO(base64.b64decode(result["content"]))) as thumb:
                    self.assertEqual(thumb.size, (32, 128))
                    top = thumb.getpixel((16, 32))
                    bottom = thumb.getpixel((16, 96))
                    self.assertGreater(top[0], top[2])
                    self.assertGreater(bottom[2], bottom[0])
                    self.assertEqual((top[3], bottom[3]), (255, 64))

    def test_missing_pillow_or_webp_is_unavailable_not_a_bad_original(self):
        header = (
            json.dumps(
                {"schema_version": 1, "operation": "thumbnail", "bytes": 1, "size": 128}
            ).encode()
            + b"\n"
        )
        run = subprocess.run(
            [sys.executable, "-I", "-S", "-B", str(Path(engine.__file__).resolve())],
            input=header + b"x",
            capture_output=True,
            timeout=5,
            check=False,
        )
        self.assertEqual(run.returncode, 0)
        self.assertEqual(json.loads(run.stdout)["error"], "media_engine_unavailable")
        from unittest.mock import patch

        with patch.object(engine.features, "check", return_value=False):
            self.assertEqual(
                engine.render(b"not decoded", 128),
                {"error": "media_engine_unavailable"},
            )

    def test_video_cover_encodes_png_with_source_quality_and_checks_bounds(self):
        with Image.new("RGB", (128, 72), (12, 34, 56)) as image:
            png = io.BytesIO()
            image.save(png, format="PNG")
            expected = io.BytesIO()
            image.save(expected, format="WEBP", quality=80)
        data = png.getvalue()
        header = {
            "schema_version": 1,
            "operation": "video_cover",
            "bytes": len(data),
            "size": 128,
        }
        run = self.call(json.dumps(header).encode() + b"\n", data)
        result = json.loads(run.stdout)
        self.assertEqual(base64.b64decode(result["content"]), expected.getvalue())
        self.assertEqual((result["width"], result["height"]), (128, 72))
        for bad in (data[:20], b"not PNG"):
            run = self.call(
                json.dumps({**header, "bytes": len(bad)}).encode() + b"\n", bad
            )
            self.assertEqual(json.loads(run.stdout)["error"], "preview_failed")
        with Image.new("RGB", (129, 72)) as image:
            oversized = io.BytesIO()
            image.save(oversized, format="PNG")
        self.assertEqual(
            engine.encode_video_cover(oversized.getvalue(), 128),
            {"error": "preview_failed"},
        )

    def test_pixel_limit_before_decode_and_non_image_rejection(self):
        def chunk(kind, data):
            return (
                struct.pack(">I", len(data))
                + kind
                + data
                + struct.pack(">I", zlib.crc32(kind + data))
            )

        oversized = (
            b"\x89PNG\r\n\x1a\n"
            + chunk(b"IHDR", struct.pack(">IIBBBBB", 10000, 4001, 8, 2, 0, 0, 0))
            + chunk(b"IDAT", zlib.compress(b""))
            + chunk(b"IEND", b"")
        )
        self.assertEqual(
            engine.render(oversized, 128), {"error": "thumbnail_too_large"}
        )
        # Pillow must not select PostScript or another external-process decoder.
        with self.assertRaises(UnidentifiedImageError):
            engine.render(b"%!PS-Adobe-3.0 EPSF-3.0\n%%BoundingBox: 0 0 10 10\n", 128)


if __name__ == "__main__":
    unittest.main()
