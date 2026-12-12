"""Application entry points and offline Go workspaces for selected workshop sources."""

import json
from pathlib import Path
import re

COMMANDS = {
    "visual-workshop": "fpl-visual",
    "video-editor": "fpl-video",
    "presentation-workshop": "fpl-presentation",
    "thought-workshop": "fpl-thought",
    "galgame-workshop": "fpl-galgame",
    "audio-annotation": "fpl-annotation",
}


def write_workspace(output: Path, core: Path, apps):
    """Use only the declared Core and toolkit versions in this source selection."""
    module = "github.com/future-props-lab/fpl-core"
    toolkit = module + "/packages/go/toolkit"
    requirements = {module: set(), toolkit: set()}
    paths = [core, core / "packages/go/toolkit", *apps]
    if len(set(paths)) != len(paths):
        raise ValueError("Duplicate Go workspace module")
    for directory in paths:
        manifest = directory / "go.mod"
        for line in manifest.read_text().splitlines():
            words = line.split("//", 1)[0].split()
            if words[:1] == ["require"]:
                words = words[1:]
            if len(words) == 2 and words[0] in requirements:
                requirements[words[0]].add(words[1])

    versions = re.findall(r"^go[ \t]+([0-9.]+)[ \t]*$", (core / "go.mod").read_text(), re.MULTILINE)
    if len(versions) != 1:
        raise ValueError("Core must declare its Go version")

    def token(directory):
        if directory.is_relative_to(output.parent):
            relative = "./" + directory.relative_to(output.parent).as_posix()
            if re.fullmatch(r"[a-zA-Z0-9_./-]+", relative):
                return relative
        # The payload build runs outside the source tree. Go requires quoted
        # paths when the user's project or build directory contains spaces.
        return json.dumps(str(directory.resolve()), ensure_ascii=False)

    lines = ["go " + versions[0], "", "use ("]
    lines.extend(token(directory) for directory in paths)
    lines.extend([")", ""])
    for name, directory in ((module, core), (toolkit, paths[1])):
        selected = requirements[name]
        if len(selected) != 1:
            raise ValueError(f"Expected one pinned revision of {name}, found {sorted(selected)}")
        lines.append(f"replace {name} {next(iter(selected))} => {token(directory)}")
    output.write_text("\n".join(lines) + "\n")
