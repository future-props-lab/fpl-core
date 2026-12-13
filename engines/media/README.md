# Shared image preview engine

A small independent Pillow 13.0.0 worker, maintained once in Core and included as
its own immutable engine closure in each application that needs it. Its Python
venv is installed from this `uv.lock`; an application must not borrow another
application's Python environment or discover a tool through Host PATH.

`engine.py` accepts one <=1024-byte JSON header line with exactly
`schema_version:1`, `operation:"thumbnail"|"video_cover"`, `bytes:1..268435456`, and
`size:128|320|640|1280`, followed by exactly that many original bytes and EOF.
It accepts only PNG/JPEG/GIF/WebP/AVIF decoders, selects the first frame, rejects
more than40M pixels, and returns bounded JSON with WebP bytes/base64, actual
width/height and the complete input SHA256. Error responses carry stable safe
codes; missing Pillow or WebP support returns `media_engine_unavailable` rather
than blaming the original. It has no account, SQL, network, source path or external-tool input.

The owning Go `apphost/mediarender` performs authorization, original FD/version
checks, full-byte binding, cancellation and bounded cache management. SVG stays
in Go's shared safe normalizer. The `video_cover` operation accepts only bounded PNG pixels already selected by
the owned Go FFmpeg adapter, verifies dimensions fit the requested box, and uses
Source WebP quality 80. It does not resize, discover tools or accept source paths.
Audio and PDF operations are not implemented.
