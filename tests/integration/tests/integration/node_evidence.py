"""Count completed Node TAP tests without publishing tool output or credentials."""

import re


def verified_tap(result, minimum=1):
    if result.returncode or minimum < 1:
        raise RuntimeError("Node 验收命令失败或未指定最低通过数量。")
    output = result.stdout
    if isinstance(output, bytes):
        output = output.decode("utf-8", errors="replace")
    counts = {}
    for name in ("tests", "pass", "fail", "cancelled", "skipped", "todo"):
        values = re.findall(rf"^# {name} (\d+)\r?$", output, re.MULTILINE)
        if len(values) != 1:
            raise RuntimeError("Node TAP 计数缺失或重复。")
        counts[name] = int(values[0])
    if (counts["pass"] < minimum or counts["pass"] != counts["tests"]
            or any(counts[key] for key in ("fail", "cancelled", "skipped", "todo"))):
        raise RuntimeError("Node 验收数量不足或存在未完成的测试。")
    return counts["pass"]
