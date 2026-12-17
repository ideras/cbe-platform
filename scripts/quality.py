#!/usr/bin/env python3
"""Check the code for copies, long and complex functions and dead code (docs/code-quality.md).

Without options it checks what the current change adds: everything that differs from the merge base with origin/main,
committed or not. It fails when the change adds a finding. --report lists every finding in the code instead (the debt), with
counts, and does not fail. --install-tools builds the pinned Go tools with the Go installed here.

Go: golangci-lint in each module (.golangci.yml), dupl for copies across modules, and deadcode once across all modules for the
functions no program or test reaches. Frontends: fallow (.fallowrc.json in each).
"""
import argparse
import concurrent.futures
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
GO_MODULES = (".", "shared/calc", "shared/clientwire", "shared/containerfile", "shared/examdoc", "shared/examimage", "shared/gradeoutput", "apps/student", "apps/proctor")
FRONTENDS = ("apps/proctor/frontend", "apps/student/frontend")
# The tools, pinned. The Go tools must be built with a Go at least as new as the one that runs them (an older build cannot read
# the standard library), so they are built here with `go install`, not downloaded.
GO_TOOLS = {
    "golangci-lint": "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0",
    "deadcode": "golang.org/x/tools/cmd/deadcode@v0.53.0",
    "dupl": "github.com/mibk/dupl@v1.1.0",
}
FALLOW = "fallow@3.53.0"
# The build tag that lets the apps build without frontend/dist (assets_bindings.go); .golangci.yml sets it for golangci-lint.
BUILD_TAGS = "bindings"
# Copies across Go modules kept on purpose: (file, file, why). They are listed as kept, never as findings.
KEPT_COPIES = (
    ("internal/workspace/glob.go", "shared/examdoc/workspace_glob.go",
     "the server does not import shared/examdoc; testdata/workspace/glob-cases.json tests both matchers"),
    ("apps/proctor/internal/dashboard/workspace_image.go", "internal/workspace/imagebuild.go",
     "the proctor's own copy of the server's JSON for an image build"),
    ("apps/proctor/internal/dashboard/grading.go", "internal/workspace/grading_admin.go",
     "the proctor's own copy of the server's JSON for a grading"),
)
# The fallow findings the report lists; the rest of `fallow` is scores and history (hotspots, coupling, refactoring targets).
FALLOW_REPORTED = ("unused-", "duplicate-export", "unresolved-import", "circular-", "code-duplication", "high-complexity")


class ToolError(Exception):
    pass


def run(command, cwd=ROOT, env=None, ok=(0,)):
    result = subprocess.run(command, cwd=cwd, env=env, capture_output=True, text=True, errors="replace")
    if result.returncode not in ok:
        raise ToolError(f"{' '.join(map(str, command[:3]))} … failed ({result.returncode}) in {cwd}:\n{result.stderr or result.stdout}")
    return result


def git(*args):
    return run(["git", *args]).stdout


def go_env(**extra):
    env = os.environ.copy()
    env["GO111MODULE"] = "on"
    # A -mod flag is refused in workspace mode (deadcode runs in one).
    env["GOFLAGS"] = " ".join(flag for flag in env.get("GOFLAGS", "").split() if not flag.startswith("-mod="))
    env.update(extra)
    return env


def go_value(name):
    return run(["go", "env", name]).stdout.strip()


def tool(name):
    """The path of a Go tool, once it is known to be built with a Go as new as the installed one."""
    gobin = Path(go_value("GOBIN") or Path(go_value("GOPATH").split(os.pathsep)[0]) / "bin")
    path = gobin / name
    if not path.is_file():
        raise ToolError(f"{name} is not installed in {gobin}: run make quality-tools")
    built = re.search(r"go(\d+)\.(\d+)", run(["go", "version", str(path)]).stdout)
    installed = re.search(r"go(\d+)\.(\d+)", go_value("GOVERSION"))
    if tuple(map(int, built.groups())) < tuple(map(int, installed.groups())):
        raise ToolError(f"{name} was built with go{'.'.join(built.groups())}, older than the installed "
                        f"go{'.'.join(installed.groups())}: run make quality-tools")
    return str(path)


def install_tools():
    for name, package in GO_TOOLS.items():
        print(f"+ go install {package}", flush=True)
        subprocess.run(["go", "install", package], check=True, env=go_env())
    print(f"fallow runs through npx ({FALLOW}).")


def merge_base(ref):
    for candidate in [ref] if ref else ["origin/main", "main"]:
        result = subprocess.run(["git", "merge-base", "HEAD", candidate], cwd=ROOT, capture_output=True, text=True)
        if result.returncode == 0:
            return result.stdout.strip()
    raise ToolError(f"no merge base with {ref or 'origin/main'}")


def changed_lines(base):
    """The lines that differ from base, by file (the working tree, committed or not); None for an untracked file: all of it."""
    lines, file = {}, None
    for line in git("diff", "-U0", "--no-color", "--no-ext-diff", base, "--").splitlines():
        if line.startswith("+++ "):
            file = line[6:] if line.startswith("+++ b/") else None
        elif line.startswith("@@") and file:
            start, count = re.match(r"@@ -\S+ \+(\d+)(?:,(\d+))? @@", line).groups()
            lines.setdefault(file, set()).update(range(int(start), int(start) + int(count or 1)))
    for file in git("ls-files", "--others", "--exclude-standard").splitlines():
        lines[file] = None
    return lines


def touches(lines, file, first, last):
    return file in lines and (lines[file] is None or any(n in lines[file] for n in range(first, last + 1)))


def module_of(file):
    return next((m for m in GO_MODULES if m != "." and file.startswith(m + "/")), ".")


# Go: golangci-lint, module by module. Its paths are relative to .golangci.yml, so to the root.
def golangci(base):
    lint, findings = tool("golangci-lint"), []
    for module in GO_MODULES:
        command = [lint, "run", "--output.json.path=stdout", "--show-stats=false", *([f"--new-from-rev={base}"] if base else []), "./..."]
        output = run(command, cwd=ROOT / module, env=go_env(), ok=(0, 1)).stdout
        for issue in json.loads(output[output.index("{"):])["Issues"] or []:
            findings.append((issue["FromLinter"], f"{issue['Pos']['Filename']}:{issue['Pos']['Line']}: [{issue['FromLinter']}] {issue['Text']}"))
    return sorted(findings, key=lambda finding: finding[1])


# Go: copies across modules (golangci-lint's dupl sees one module at a time).
def copies_across_modules(lines):
    threshold = re.search(r"dupl:\s*\n\s*threshold:\s*(\d+)", (ROOT / ".golangci.yml").read_text()).group(1)
    files = [f for f in git("ls-files", "--cached", "--others", "--exclude-standard", "*.go").splitlines()
             if not re.search(r"(^|/)(testdata|node_modules|vendor)/|^docs/", f) and (ROOT / f).is_file()]
    pairs = {}
    for line in run([tool("dupl"), "-t", threshold, "-plumbing", *files]).stdout.splitlines():
        match = re.match(r"(.+?):(\d+)-(\d+): duplicate of (.+?):(\d+)-(\d+)$", line)
        if match:
            a, b = (match[1], int(match[2]), int(match[3])), (match[4], int(match[5]), int(match[6]))
            if module_of(a[0]) != module_of(b[0]):
                pairs.setdefault(frozenset((a[0], b[0])), (a, b))
    findings, kept = [], []
    for a, b in sorted(pairs.values()):
        if lines is not None and not (touches(lines, *a) or touches(lines, *b)):
            continue
        text = f"{a[0]}:{a[1]}-{a[2]}: also at {b[0]}:{b[1]}-{b[2]}"
        why = next((why for x, y, why in KEPT_COPIES if {x, y} == {a[0], b[0]}), None)
        (kept if why else findings).append(f"{text} (kept: {why})" if why else f"{text} [dupl across modules]")
    return findings, kept


# Go: functions no program or test reaches, on the host's OS and on Windows (macOS needs cgo, so only a Mac can check it).
def dead_functions(tree):
    deadcode, modules = tool("deadcode"), [m for m in GO_MODULES if (tree / m / "go.mod").is_file()]
    targets = [{}] + ([{"GOOS": "windows", "CGO_ENABLED": "0"}] if go_value("GOOS") != "windows" else [])
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp, "go.work")
        version = re.search(r"^go (\S+)", (tree / "go.mod").read_text(), re.M).group(1)
        work.write_text(f"go {version}\n\nuse (\n" + "".join(f"\t{(tree / m).resolve()}\n" for m in modules) + ")\n")
        patterns = ["./..." if m == "." else f"./{m}/..." for m in modules]

        def dead(target):
            output = run([deadcode, "-test", "-tags", BUILD_TAGS, "-filter", "^exam-platform", *patterns], cwd=tree,
                         env=go_env(GOWORK=str(work), **target)).stdout
            return {(m[1], m[3]): f"{m[1]}:{m[2]}: [deadcode] {m[3]} is unreachable"
                    for m in re.finditer(r"^(.+?):(\d+):\d+: unreachable func: (\S+)$", output, re.M)}

        with concurrent.futures.ThreadPoolExecutor() as pool:
            results = list(pool.map(dead, targets))
    return {key: results[0][key] for key in set.intersection(*(set(r) for r in results))}


def dead_functions_at(base):
    """The dead functions of the base, from a cache by commit: the base is mostly the same commit of main."""
    cache = Path(os.environ.get("XDG_CACHE_HOME") or Path.home() / ".cache") / "cbe-quality" / f"deadcode-{base}-{go_value('GOOS')}.json"
    if cache.is_file():
        return {tuple(key) for key in json.loads(cache.read_text())}
    with tempfile.TemporaryDirectory() as tmp:
        tree = Path(tmp, "base")
        git("worktree", "add", "--detach", str(tree), base)
        try:
            keys = set(dead_functions(tree))
        finally:
            git("worktree", "remove", "--force", str(tree))
    cache.parent.mkdir(parents=True, exist_ok=True)
    cache.write_text(json.dumps(sorted(keys)))
    return keys


# Frontends: fallow audit decides with its own base snapshot which findings the change introduces.
def fallow_audit(frontend, base):
    output = run(["npx", "--yes", FALLOW, "audit", "--base", base, "--format", "json"], cwd=ROOT / frontend, ok=(0, 1)).stdout
    data, findings = json.loads(output[output.index("{"):]), []

    def warning(item):
        return "" if item.get("effective_severity") == "error" else " (warning only)"

    for kind, items in data["dead_code"].items():
        for item in items if isinstance(items, list) else []:
            if item.get("introduced"):
                name = next((str(item[k]) for k in ("export_name", "member_name", "specifier", "name") if k in item), "")
                findings.append(f"{frontend}/{item['path']}:{item.get('line', 1)}: [fallow {kind.replace('_', '-')}] {name}{warning(item)}")
    for item in data["complexity"]["findings"]:
        if item.get("introduced"):
            findings.append(f"{frontend}/{item['path']}:{item['line']}: [fallow complexity] {item['name']}: cyclomatic "
                            f"{item['cyclomatic']}, cognitive {item['cognitive']}, {item['line_count']} lines{warning(item)}")
    for group in data["duplication"]["clone_groups"]:
        if group.get("introduced"):
            first, *others = group["instances"]
            findings.append(f"{frontend}/{first['file']}:{first['start_line']}-{first['end_line']}: [fallow copy] {group['line_count']} "
                            "lines, also at " + ", ".join(f"{o['file']}:{o['start_line']}-{o['end_line']}" for o in others) + warning(group))
    return data["verdict"], findings


def fallow_report(frontend):
    output = run(["npx", "--yes", FALLOW, "--format", "compact"], cwd=ROOT / frontend, ok=(0, 1)).stdout
    return [f"{frontend}: {line}" for line in output.splitlines() if line.startswith(FALLOW_REPORTED)]


def section(title, lines):
    print(f"\n== {title}: {len(lines) or 'none'}", flush=True)
    for line in lines:
        print(f"  {line}")


def check(base, areas):
    lines, failed = changed_lines(base), 0
    print(f"Checking what differs from {base[:9]} (the merge base), committed or not.")
    if "go" in areas:
        findings = [text for _, text in golangci(base)]
        section("Go: copies, long and complex functions, unused code (golangci-lint)", findings)
        copies, kept = copies_across_modules(lines)
        section("Go: copies across modules (dupl)", copies)
        for line in kept:
            print(f"  note: {line}")
        dead, dead_before = dead_functions(ROOT), dead_functions_at(base)
        new = sorted(text for key, text in dead.items() if key not in dead_before)
        section("Go: functions no program or test reaches any more (deadcode)", new)
        failed += len(findings) + len(copies) + len(new)
    if "frontend" in areas:
        for frontend in FRONTENDS:
            verdict, findings = fallow_audit(frontend, base)
            section(f"{frontend}: fallow audit, verdict {verdict}", findings)
            if verdict == "fail" or any("(warning only)" not in f for f in findings):
                failed += 1
    if failed:
        print("\nThe change adds findings: fix them, or keep one on purpose with a comment that says why (docs/code-quality.md).")
        return 1
    print("\nNothing new: the change adds no copies, long or complex functions or dead code.")
    return 0


def report(areas):
    counts = []
    if "go" in areas:
        findings = golangci(None)
        section("Go (golangci-lint)", [text for _, text in findings])
        for linter in ("dupl", "funlen", "gocognit", "unused"):
            counts.append((f"Go {linter}", sum(f[0] == linter for f in findings)))
        copies, kept = copies_across_modules(None)
        section("Go: copies across modules (dupl)", copies + kept)
        dead = sorted(dead_functions(ROOT).values())
        section("Go: functions no program or test reaches (deadcode)", dead)
        counts += [("Go copies across modules", len(copies)), ("Go dead functions", len(dead))]
    if "frontend" in areas:
        for frontend in FRONTENDS:
            findings = fallow_report(frontend)
            section(f"{frontend} (fallow)", findings)
            for kind in ("unused", "duplicate-export", "code-duplication", "high-complexity"):
                counts.append((f"{frontend.split('/')[1]} {kind}", sum(f.split(": ", 1)[1].startswith(kind) for f in findings)))
    print("\n== Counts")
    for name, count in counts:
        print(f"  {name:38} {count}")
    return 0


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--report", action="store_true", help="list every finding in the code, with counts, without failing")
    parser.add_argument("--base", help="check what differs from the merge base with this ref (default: origin/main)")
    parser.add_argument("--only", choices=("go", "frontend"), help="check only the Go code or only the frontends")
    parser.add_argument("--install-tools", action="store_true", help="build the pinned Go tools with the installed Go")
    args = parser.parse_args()
    areas = (args.only,) if args.only else ("go", "frontend")
    try:
        if args.install_tools:
            install_tools()
            return 0
        return report(areas) if args.report else check(merge_base(args.base), areas)
    except ToolError as error:
        print(f"\nquality: {error}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
