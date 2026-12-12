"""The suite supplies its scripts while the combination supplies source, tools and data roots."""

from pathlib import Path
import sys

SUITE = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(SUITE / "scripts"))
from go_environment import acceptance_root

ROOT = acceptance_root(SUITE)
