"""Compatibility entrypoint for the Core development desktop identity helper."""
from pathlib import Path
import runpy

if __name__ == "__main__":
    runpy.run_path(str((Path(__file__).parent / '../../../packages/desktop-runtime/prepare-development-app.py').resolve()), run_name="__main__")
