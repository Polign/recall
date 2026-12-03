"""`polign-recall ARGS` runs the `recall` binary with ARGS.

Tools that run a PyPI package by its own name, `uvx polign-recall mcp -write`
among them, look for a command called `polign-recall`. This is that command:
it finds the `recall` binary the platform wheel installed and hands over.
"""

from __future__ import annotations

import os
import subprocess
import sys

from .client import recall_bin


def main() -> None:
    path = recall_bin()
    if path is None:
        sys.exit("polign-recall: no `recall` binary found. This platform has no polign-recall wheel with one inside; "
                 "install recall (https://github.com/Polign/recall) and put it on PATH, or set RECALL_BIN.")
    args = [path, *sys.argv[1:]]
    if sys.platform == "win32":
        # Windows has no real exec: the parent would exit while the child runs.
        try:
            sys.exit(subprocess.call(args))
        except KeyboardInterrupt:
            sys.exit(130)
    os.execv(path, args)


if __name__ == "__main__":
    main()
