#!/usr/bin/env python3
"""Say whether a run of the workflow needs its macOS jobs: prints macos=true or macos=false for $GITHUB_OUTPUT, and why on standard error.

GitHub has few macOS ARM64 machines: a job that gets none fails after a long wait, with nothing wrong in the change. So a pull request
runs macOS only when it touches what differs there: code that names darwin, what the programs are built from (go.mod) or the pipeline.
main and the release tags always run it, before anything is released."""

import argparse
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]
PIPELINE = (".github/workflows/", "scripts/ci/")


def reason(path, root=ROOT):
    """Why a changed file needs macOS, or "" when it does not."""
    if path.startswith(PIPELINE):
        return "the pipeline"
    if Path(path).name == "go.mod":
        return "the Go version or a dependency"
    if "darwin" in path.lower():
        return "macOS code"
    file = root / path
    if path.endswith(".go") and file.is_file() and "darwin" in file.read_text(encoding="utf-8", errors="replace"):
        return "names darwin"
    return ""


def changed_files():
    """What the pull request changes: the workflow checks out its merge commit, whose first parent is the base branch."""
    return subprocess.run(["git", "diff", "--name-only", "--no-renames", "-z", "HEAD^1", "HEAD"], cwd=ROOT, check=True,
                          text=True, stdout=subprocess.PIPE).stdout.split("\0")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--event", required=True, help="github.event_name")
    event = parser.parse_args().event
    if event != "pull_request":
        print(f"macOS runs: always on {event}", file=sys.stderr)
        print("macos=true")
        return
    found = [(path, why) for path in changed_files() if (why := reason(path))]
    for path, why in found:
        print(f"macOS runs: {path} ({why})", file=sys.stderr)
    if not found:
        print("macOS does not run: nothing in this pull request is particular to it", file=sys.stderr)
    print(f"macos={'true' if found else 'false'}")


if __name__ == "__main__":
    main()
