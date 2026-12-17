package dashboard

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

const (
	// maxOutputLines is how much of a check's output a report shows; the format asks for about 30 lines.
	maxOutputLines = 30
	outputCut      = "(salida recortada)"
	// serverLogCut is what the exam server ends a log with when it was over 8 KiB (cutLog, internal/workspace/grading.go).
	serverLogCut  = "\n… (the log was cut here)"
	tracebackHead = "Traceback (most recent call last)"
	brokenRune    = "\uFFFD"
)

// checkDetails are how the detail of a check begins, for the grade programs written before they could give their own details. They tell
// where a check's name ends, because a name may hold ": " itself, and that a log is a list of checks at all. The list does not grow: a
// grade program with other messages writes its details.
var checkDetails = []string{
	"Traceback", "esperado ", "OK", "terminate called", "In file included",
	"contenido incorrecto", "muestras incorrectas", "tamaño o tipo incorrecto", "estado incorrecto",
	"retorno, entrada o límites incorrectos", "se modificó una entrada", "tiempo agotado", "código ",
}

var (
	logNewlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")
	logColors   = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	// compilerLine is a line that GCC or its linker starts at the margin: a location, a scope ("In function"), their own notes.
	compilerLine = regexp.MustCompile(`^(?:In file included from |[^\s:]+\.\w+:\d+(?::\d+)?:(?: |$)|[^\s:]+\.\w+: (?:In|At) |` +
		`(?:cc1|cc1plus|collect2|\S*/ld): |[^\s:]+:\(\.\w+|compilation terminated\.)`)
	compilerError = regexp.MustCompile(`:\d+:\d+: (?:fatal )?(?:error|warning):|/ld: |undefined reference to`)
	// cutDiagnostic is a diagnostic as the last line of a transcript: GCC always prints the source under it, so the rest is missing.
	cutDiagnostic = regexp.MustCompile(`:\d+:\d+: (?:fatal )?(?:error|warning):`)
	errorMessage  = regexp.MustCompile(`(?:fatal )?error: .+`)
	errorName     = regexp.MustCompile(`^[\w.]*(?:Error|Exception)$`)
	pythonFrame   = regexp.MustCompile(`^\s*File "(.+?)", line (\d+)(?:, in (.+))?$`)
	pythonCarets  = regexp.MustCompile(`^[\s^~]+$`)
	// graderPath is a path in the grader's own folder, which a student may not see.
	graderPath = regexp.MustCompile(`/grading(?:/[^\s'":,;)]*|\b)`)
)

var sourceLanguages = map[string]string{
	".py": "python", ".c": "c", ".cc": "cpp", ".cpp": "cpp", ".cxx": "cpp", ".h": "cpp", ".hpp": "cpp",
}

// reportDetails are the details blocks of a TODO: those that the grade program wrote, or else what its log says. The grader's frames and
// paths are left out of both; only the grade program knows what else of it a student may not see.
func reportDetails(row evaluationRow) []EvaluationDetail {
	if row.details == nil {
		return detailsFromLog(row.feedback)
	}
	details := make([]EvaluationDetail, 0, len(row.details))
	for _, given := range row.details {
		text := given.Text
		if given.Kind == "text" || given.Kind == "output" {
			text = strings.Join(withoutGraderFrames(strings.Split(logNewlines.Replace(text), "\n")), "\n")
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		detail := newEvaluationDetail(given.Kind, text)
		detail.Lang, detail.Tone = given.Lang, given.Tone
		details = append(details, detail)
	}
	return details
}

// detailsFromLog is a TODO's log as the details blocks of the evaluation format: the student's lines of a traceback as code, what
// the checks, the compiler and a crash printed as output. A log that is not a list of checks is one block of text. Nothing of the
// grader's own files is in them, and a log that says something always gives at least one block.
func detailsFromLog(log string) []EvaluationDetail {
	log = strings.TrimRight(logColors.ReplaceAllString(logNewlines.Replace(log), ""), " \t\n")
	if log == "" {
		return []EvaluationDetail{}
	}
	body, cut := strings.CutSuffix(log, serverLogCut)
	checks, known := parseLog(body)
	if !known {
		text := strings.Join(withoutGraderFrames(strings.Split(log, "\n")), "\n")
		if strings.TrimSpace(text) == "" {
			text = outputCut
		}
		return []EvaluationDetail{newEvaluationDetail("text", text)}
	}
	checks[len(checks)-1].cut = cut
	var groups logGroups
	for _, check := range checks {
		groups.add(check)
	}
	return groups.details()
}

func newEvaluationDetail(kind, text string) EvaluationDetail {
	return EvaluationDetail{Kind: kind, Text: graderPath.ReplaceAllString(text, "…")}
}

type checkKind int

const (
	noteCheck checkKind = iota // a line that is not a check
	plainCheck
	tracebackCheck
	transcriptCheck // of the compiler, or of a C++ program that aborted
)

// logCheck is one check of a log, "name: detail", with the lines that belong to it.
type logCheck struct {
	kind  checkKind
	name  string
	line  string   // as printed, with the name
	lines []string // the detail, then the lines under it
	cut   bool     // its end is missing
}

// parseLog splits a log into its checks and notes. known is false when no line of it is a check as a grade program writes them.
func parseLog(log string) (checks []logCheck, known bool) {
	lines := strings.Split(log, "\n")
	for i := 0; i < len(lines); {
		line := lines[i]
		i++
		if strings.TrimSpace(line) == "" {
			continue
		}
		check, recognized := splitCheck(line)
		known = known || recognized
		n := check.linesUnder(lines[i:])
		check.lines = append(check.lines, lines[i:i+n]...)
		i += n
		check.classify()
		checks = append(checks, check)
	}
	return checks, known
}

// splitCheck separates a check's name from its detail: at the first ": " before a detail that is known, or else at the first one.
// The output of Python, the compiler or a crash may also come with no name.
func splitCheck(line string) (check logCheck, known bool) {
	if strings.HasPrefix(line, tracebackHead) || strings.HasPrefix(line, "terminate called") || compilerLine.MatchString(line) {
		return logCheck{kind: plainCheck, line: line, lines: []string{line}}, true
	}
	for start := 0; ; {
		at := strings.Index(line[start:], ": ")
		if at < 0 {
			break
		}
		name, detail := line[:start+at], line[start+at+2:]
		if knownDetail(detail) {
			return logCheck{kind: plainCheck, name: name, line: line, lines: []string{detail}}, true
		}
		start += at + 2
	}
	if name, detail, found := strings.Cut(line, ": "); found {
		return logCheck{kind: plainCheck, name: name, line: line, lines: []string{detail}}, false
	}
	return logCheck{kind: noteCheck, line: line, lines: []string{line}}, false
}

func knownDetail(detail string) bool {
	return compilerLine.MatchString(detail) ||
		slices.ContainsFunc(checkDetails, func(head string) bool { return strings.HasPrefix(detail, head) })
}

// linesUnder counts the lines after a check's own that belong to it.
func (c *logCheck) linesUnder(lines []string) int {
	n := 0
	if c.kind == noteCheck {
		return n
	}
	if !c.isTraceback() {
		for n < len(lines) && (isIndented(lines[n]) || compilerLine.MatchString(lines[n])) {
			n++
		}
		return n
	}
	for n < len(lines) && isIndented(lines[n]) {
		n++
	}
	// The error ends a traceback and is not indented. A grade program may have cut the traceback before it: then this is the next check.
	if n < len(lines) && strings.TrimSpace(lines[n]) != "" {
		if next, known := splitCheck(lines[n]); !known || errorName.MatchString(next.name) {
			n++
		}
	}
	return n
}

func (c *logCheck) isTraceback() bool { return strings.HasPrefix(c.lines[0], "Traceback") }

func (c *logCheck) classify() {
	switch {
	case c.kind == noteCheck:
	case c.isTraceback():
		c.kind = tracebackCheck
	case strings.HasPrefix(c.lines[0], "terminate called"),
		strings.HasPrefix(c.lines[0], "In file included"),
		slices.ContainsFunc(c.lines, compilerError.MatchString):
		c.kind = transcriptCheck
	}
}

func isIndented(line string) bool {
	return strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
}

// logGroup is what one or more checks show: those that failed in the same way are shown once, with all their names.
type logGroup struct {
	kind  checkKind
	names []string
	code  []string
	lang  *string
	lines []string
	cut   bool
}

// logGroups are the groups of a log in the order of their first check.
type logGroups []*logGroup

func (g *logGroups) add(check logCheck) {
	next := &logGroup{kind: check.kind, lines: check.lines, cut: check.cut}
	switch check.kind {
	case plainCheck:
		next.lines = withoutGraderFrames(append([]string{check.line}, check.lines[1:]...))
		if len(*g) > 0 && (*g)[len(*g)-1].kind == plainCheck {
			run := (*g)[len(*g)-1]
			run.lines, run.cut = append(run.lines, next.lines...), run.cut || next.cut
			return
		}
	case tracebackCheck, transcriptCheck:
		if check.name != "" {
			next.names = []string{check.name}
		}
		next.trim()
		for _, group := range *g {
			if group.kind == next.kind && group.cut == next.cut && slices.Equal(group.code, next.code) && slices.Equal(group.lines, next.lines) {
				group.names = append(group.names, next.names...)
				return
			}
		}
	}
	*g = append(*g, next)
}

// trim leaves in a traceback or a transcript what the student may see, and notices when its end is missing.
func (g *logGroup) trim() {
	last := len(g.lines) - 1
	if broken, found := strings.CutSuffix(g.lines[last], brokenRune); found {
		// The grade program cut its output inside a character. A diagnostic that has no message left says nothing.
		g.cut = true
		g.lines[last] = strings.TrimRight(broken, brokenRune+" ")
		if strings.HasSuffix(g.lines[last], ":") {
			g.lines = g.lines[:last]
		}
	}
	if g.kind == tracebackCheck {
		g.trimTraceback()
		return
	}
	if len(g.lines) > 0 && cutDiagnostic.MatchString(g.lines[len(g.lines)-1]) {
		g.cut = true
	}
	g.lines = withoutHarness(g.lines)
}

// trimTraceback keeps the frames of the student's files, their source as code, and the error. Without an error the end is missing.
func (g *logGroup) trimTraceback() {
	var output []string
	student, ended := false, false
	for _, line := range g.lines {
		text := strings.TrimSpace(line)
		frame := pythonFrame.FindStringSubmatch(line)
		switch {
		case frame != nil:
			var file string
			if file, student = strings.CutPrefix(frame[1], "/work/"); student {
				output = append(output, frameLocation(file, frame[2], frame[3]))
				if lang, found := sourceLanguages[path.Ext(file)]; found && g.lang == nil {
					g.lang = &lang
				}
			}
		case strings.HasPrefix(text, `File "`): // a frame that was cut
			student = false
		case strings.HasPrefix(text, "[Previous line repeated"):
			if student {
				output = append(output, text)
			}
		case isIndented(line):
			if student && !pythonCarets.MatchString(line) {
				g.code = append(g.code, strings.TrimRight(line, " \t"))
			}
		case !strings.HasPrefix(line, "Traceback"):
			output, ended = append(output, line), true
		}
	}
	if len(output) == 0 {
		output = []string{tracebackHead + ":"}
	}
	g.code, g.lines, g.cut = dedent(g.code), output, g.cut || !ended
}

func frameLocation(file, line, function string) string {
	location := file + ", línea " + line
	if function != "" {
		location += ", en " + function
	}
	return location
}

func dedent(lines []string) []string {
	indent := -1
	for _, line := range lines {
		if width := len(line) - len(strings.TrimLeft(line, " \t")); indent < 0 || width < indent {
			indent = width
		}
	}
	for i := range lines {
		lines[i] = lines[i][indent:]
	}
	return lines
}

// withoutGraderFrames drops the grader's frames, and the source under them, from lines that were not read as a traceback.
func withoutGraderFrames(lines []string) []string {
	var kept []string
	grader := false
	for _, line := range lines {
		if text := strings.TrimSpace(line); strings.HasPrefix(text, `File "`) {
			grader = strings.Contains(text, "/grading/")
		} else if !isIndented(line) {
			grader = false
		}
		if !grader {
			kept = append(kept, line)
		}
	}
	return kept
}

// withoutHarness drops the lines of a transcript about the grader's own files, with the source under them. When the errors are all
// there (the student's function has another signature, for instance), their messages stay, without the place.
func withoutHarness(lines []string) []string {
	var kept, messages []string
	harness := false
	for _, line := range lines {
		if strings.Contains(line, "/grading/") {
			harness = true
			if message := errorMessage.FindString(line); message != "" {
				messages = append(messages, message)
			}
			continue
		}
		harness = harness && isIndented(line)
		if !harness {
			kept = append(kept, line)
		}
	}
	if slices.ContainsFunc(kept, errorMessage.MatchString) {
		return kept
	}
	return append(messages, kept...)
}

func (g logGroups) details() []EvaluationDetail {
	details := make([]EvaluationDetail, 0, len(g))
	for _, group := range g {
		if len(group.code) > 0 {
			code := newEvaluationDetail("code", strings.Join(group.code, "\n"))
			code.Lang = group.lang
			details = append(details, code)
		}
		kind := "output"
		if group.kind == noteCheck {
			kind = "text"
		}
		details = append(details, newEvaluationDetail(kind, group.output()))
	}
	return details
}

func (g *logGroup) output() string {
	lines, cut := g.lines, g.cut
	if len(g.names) > 0 {
		lines = append([]string{strings.Join(g.names, ", ") + ":"}, lines...)
	}
	if len(lines) > maxOutputLines {
		lines, cut = lines[:maxOutputLines], true
	}
	if cut {
		lines = append(slices.Clone(lines), outputCut)
	}
	return strings.Join(lines, "\n")
}
