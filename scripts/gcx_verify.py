"""Read JSON from gcx for the Grafana verification CLIs."""

from __future__ import annotations

import argparse
import json
import subprocess
from typing import Any


def gcx_command(args: argparse.Namespace, *parts: str) -> list[str]:
    return [args.gcx, *parts, "--context", args.context]


def gcx_json(args: argparse.Namespace, *parts: str) -> Any:
    completed = subprocess.run(
        gcx_command(args, *parts, "-o", "json"),
        check=True,
        text=True,
        stdout=subprocess.PIPE,
    )
    return json.loads(completed.stdout)
