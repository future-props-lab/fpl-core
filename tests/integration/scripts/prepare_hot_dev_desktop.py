"""Give a cached macOS development shell its own application identity."""

import argparse
import hashlib
import json
import plistlib
import shutil
import subprocess
from pathlib import Path


def prepare(root, electron, identity, title):
    source = electron.parents[2]
    brand = root / ".runtime/assets/brand" / f"{identity}-mark.png"
    icon = brand if brand.is_file() else root / "src/icon.png"
    digest = hashlib.sha256()
    for data in [
        Path(__file__).read_bytes(),
        (source / "Contents/Info.plist").read_bytes(),
        icon.read_bytes(),
        json.dumps([str(electron), electron.stat().st_mtime_ns, identity, title]).encode(),
    ]:
        digest.update(data)
    cache = root / ".runtime/hot-dev/desktop-apps" / digest.hexdigest()[:20]
    bundle = cache / f"{title}.app"
    executable = bundle / "Contents/MacOS/Electron"
    receipt = cache / "ready.json"
    if receipt.is_file() and executable.is_file():
        return executable
    cache.mkdir(parents=True, exist_ok=True)
    if bundle.exists():
        shutil.rmtree(bundle)
    shutil.rmtree(cache / "workshop.iconset", ignore_errors=True)
    subprocess.run(["/bin/cp", "-cR", str(source), str(bundle)], check=True)
    info_path = bundle / "Contents/Info.plist"
    info = plistlib.loads(info_path.read_bytes())
    info.update(
        CFBundleName=title,
        CFBundleDisplayName=title,
        CFBundleIdentifier=f"lab.futureprops.hotdev.{identity}",
        CFBundleIconFile="workshop.icns",
    )
    iconset = cache / "workshop.iconset"
    iconset.mkdir()
    for size in [16, 32, 128, 256, 512]:
        for scale in [1, 2]:
            suffix = "@2x" if scale == 2 else ""
            subprocess.run(
                ["/usr/bin/sips", "-z", str(size * scale), str(size * scale),
                 str(icon), "--out", str(iconset / f"icon_{size}x{size}{suffix}.png")],
                check=True, stdout=subprocess.DEVNULL,
            )
    subprocess.run(
        ["/usr/bin/iconutil", "-c", "icns", str(iconset), "-o",
         str(bundle / "Contents/Resources/workshop.icns")], check=True,
    )
    info_path.write_bytes(plistlib.dumps(info))
    subprocess.run(["/usr/bin/codesign", "--force", "--deep", "--sign", "-", str(bundle)], check=True)
    subprocess.run(["/usr/bin/codesign", "--verify", "--deep", "--strict", str(bundle)], check=True)
    receipt.write_text(json.dumps({"id": identity, "title": title}))
    return executable


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", type=Path, required=True)
    parser.add_argument("--electron", type=Path, required=True)
    parser.add_argument("--id", required=True)
    parser.add_argument("--title", required=True)
    args = parser.parse_args()
    print(prepare(args.root.resolve(), args.electron.absolute(), args.id, args.title))
