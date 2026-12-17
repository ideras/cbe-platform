"""The details of a TODO: the blocks a student reads in the evaluation report, below the verdict.

Copy this file into your exam's grading/ folder and change it as your exam needs. It needs Python 3 and nothing else.

    from details import details, note

    checks = [("Pila vacía", ""), ("Un elemento", "esperado 3, obtenido 2")]
    result["details"] = details(checks) + [note("Revisa `cima`.", "warning")]

A check is its name and everything it printed, or "" when it passed. Checks that failed in the same way are shown once, with all their
names. What the server takes: up to 50 blocks and 16 KiB of text in a TODO; with more, or with a block it does not know, it leaves the
details out and the report is made from the log. A student reads all of it: nothing of grading/ may be in a block you write yourself.
"""
import os
import re

WORK = os.environ.get("WORK", "/work").rstrip("/") + "/"  # the student's files
GRADING = os.path.dirname(os.path.abspath(__file__)) + "/"  # yours: never shown
LANGUAGES = {".py": "python", ".c": "c", ".cc": "cpp", ".cpp": "cpp", ".cxx": "cpp", ".h": "cpp", ".hpp": "cpp", ".java": "java", ".js": "javascript"}

PASSED = "OK"
CUT = "(salida recortada)"
MAX_LINES, MAX_LINE, MAX_BLOCKS, MAX_BYTES = 30, 400, 50, 16 << 10

FRAME = re.compile(r'\s*File "(.+?)", line (\d+)(?:, in (.+))?$')
CARETS = re.compile(r"[\s^~]+$")
ERROR = re.compile(r"(?:fatal )?error: .+")


def text(message):
    """Feedback in your own words. `backticks` are inline code."""
    return {"kind": "text", "text": message}


def note(message, tone="info"):
    """A callout; tone is "info", "warning" or "error"."""
    return {"kind": "note", "text": message, "tone": tone}


def code(source, lang=None):
    """Source code; lang gives it its colors ("python", "cpp", "c"...)."""
    return {"kind": "code", "text": source, "lang": lang}


def output(printed):
    """What a program printed, as it printed it, cut to MAX_LINES lines."""
    lines = [line if len(line) <= MAX_LINE else line[:MAX_LINE] + "…" for line in printed.rstrip().splitlines()]
    if len(lines) > MAX_LINES:
        lines = lines[:MAX_LINES] + [CUT]
    return {"kind": "output", "text": "\n".join(lines)}


def details(checks):
    """The blocks of a TODO's checks: a list of (name, what it printed)."""
    groups = []  # [names, source, lang, lines]; a run of one-line checks has no names
    for name, printed in checks:
        source, lang, lines = _read(printed.strip("\n"))
        if not source and len(lines) == 1 and "Traceback" not in printed:
            if not groups or groups[-1][0]:
                groups.append([[], "", None, []])
            groups[-1][3].append(f"{name}: {lines[0]}")
            continue
        same = next((group for group in groups if group[0] and group[1:] == [source, lang, lines]), None)
        if same:
            same[0].append(name)
        else:
            groups.append([[name], source, lang, lines])
    blocks = []
    for names, source, lang, lines in groups:
        if source:
            blocks.append(code(source, lang))
        blocks.append(output("\n".join(([", ".join(names) + ":"] if names else []) + lines)))
    return _fit(blocks)


def _read(printed):
    """(source, language, lines to show) of what a check printed."""
    if not printed.strip():
        return "", None, [PASSED]
    lines = printed.splitlines()
    start = next((i for i, line in enumerate(lines) if line.startswith("Traceback (most recent call last)")), None)
    if start is not None:
        return _traceback(lines[start:])
    return "", None, _without_grader(lines)


def _traceback(lines):
    """Only the frames of the student's files: their source, where they are, and the error."""
    source, lang, shown, student = [], None, [], False
    for line in lines:
        frame = FRAME.match(line)
        if frame:
            path, number, function = frame.groups()
            student = path.startswith(WORK) and not path.startswith(GRADING)
            if student:
                path = path[len(WORK):]
                lang = lang or LANGUAGES.get(os.path.splitext(path)[1])
                shown.append(f"{path}, línea {number}" + (f", en {function}" if function else ""))
        elif line.startswith("    "):
            if student and not CARETS.match(line):
                source.append(line[4:].rstrip())
        elif line.strip() and not line.startswith("Traceback"):
            shown.append(line.strip().replace(WORK, "").replace(GRADING, ""))
    return "\n".join(source), lang, shown


def _without_grader(lines):
    """A compiler's or a program's output without the lines about the grader's files, and without the source under them. When the only
    errors are there, their messages stay: the student's function may have another name or other arguments."""
    shown, messages, hidden = [], [], False
    for line in lines:
        if GRADING in line:
            hidden = True
            messages += ERROR.findall(line)
            continue
        hidden = hidden and line.startswith((" ", "\t"))
        if not hidden:
            shown.append(line)
    if any(ERROR.search(line) for line in shown):
        return shown
    return messages + shown or [CUT]


def _fit(blocks):
    """The blocks that the server takes; it would leave them all out if there were more."""
    size, kept = 0, []
    for block in blocks:
        size += len(block["text"].encode())
        if size > MAX_BYTES - 1024 or len(kept) == MAX_BLOCKS - 5:  # room for the notes that grade adds
            return kept + [text(CUT)]
        kept.append(block)
    return kept
