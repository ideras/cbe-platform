package examdoc

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"exam-platform/shared/calc"
)

// settings is what the front matter says about the exam as a whole.
type settings struct {
	exam   Exam
	points *float64
}

// splitFrontMatter separates the leading "---" block from the Markdown body. lines is how many lines the block used, so
// positions in the body can be reported as lines of the whole file.
func splitFrontMatter(source []byte) (front []string, body []byte, lines int, err error) {
	text := string(source)
	first, rest, found := strings.Cut(text, "\n")
	if strings.TrimRight(first, " \t\r") != "---" {
		return nil, nil, 0, fmt.Errorf("line 1: the file must start with a front matter block opened by ---")
	}
	lines = 1
	for found {
		var line string
		line, rest, found = strings.Cut(rest, "\n")
		lines++
		if strings.TrimRight(line, " \t\r") == "---" {
			return front, []byte(rest), lines, nil
		}
		front = append(front, strings.TrimRight(line, "\r"))
	}
	return nil, nil, 0, fmt.Errorf("line 1: the front matter block is not closed by a --- line")
}

// parseFrontMatter reads the front matter of a question exam: "key: value" lines. Values may be quoted; # starts a comment line.
func parseFrontMatter(lines []string, report func(int, string, ...any)) settings {
	var s settings
	s.exam.Navigation = FreeNavigation
	seen := readFrontMatter(lines, report, func(line int, key, value string) {
		if s.common(line, key, value, report) {
			return
		}
		switch key {
		case "navigation":
			if value != FreeNavigation && value != ForwardOnly {
				report(line, "navigation must be %s or %s", FreeNavigation, ForwardOnly)
				return
			}
			s.exam.Navigation = value
		default:
			report(line, "unknown front matter key %q", key)
		}
	})
	s.requireBasics(seen, report)
	return s
}

// readFrontMatter walks the "key: value" lines and calls handle once for each key with its value unquoted. It reports a line that
// is not a pair, a key that is set twice and a quote that does not close, and returns the keys it handled.
func readFrontMatter(lines []string, report func(int, string, ...any), handle func(line int, key, value string)) map[string]bool {
	seen := map[string]bool{}
	for i, raw := range lines {
		line := i + 2
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, value, ok := strings.Cut(trimmed, ":")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok || key == "" {
			report(line, "front matter lines must look like key: value")
			continue
		}
		if seen[key] {
			report(line, "%s is set twice", key)
			continue
		}
		seen[key] = true
		if unquoted, err := unquote(value); err != nil {
			report(line, "%s: %v", key, err)
			continue
		} else {
			value = unquoted
		}
		handle(line, key, value)
	}
	return seen
}

// common reads the keys that question exams and workspace exams share, and says whether key is one of them. Everything it
// finds wrong it reports with the line.
func (s *settings) common(line int, key, value string, report func(int, string, ...any)) bool {
	switch key {
	case "title":
		s.exam.Title = value
	case "duration":
		if seconds, ok := wholeSeconds(value); ok {
			s.exam.DurationSeconds = seconds
		} else {
			report(line, "duration must be a positive length of time in whole seconds, such as 80m or 1h20m")
		}
	case "grace":
		if seconds, ok := wholeSeconds(value); ok {
			s.exam.GraceSeconds = &seconds
		} else {
			report(line, "grace must be a positive length of time in whole seconds, such as 2m or 30s")
		}
	case "focus_threshold":
		report(line, "focus_threshold is set in the proctor's Settings now")
	case "min_volume":
		volume, err := strconv.Atoi(strings.TrimSuffix(value, "%"))
		if err != nil || volume < 0 || volume > 100 {
			report(line, "min_volume must be a whole number from 0 to 100")
			return true
		}
		s.exam.MinVolumePercent = &volume
	case "opens_at", "closes_at":
		s.window(line, key, value, report)
	case "points":
		points, err := strconv.ParseFloat(value, 64)
		if err != nil || !(points > 0) || points > maxPoints {
			report(line, "points must be a positive number")
			return true
		}
		s.points = &points
	case "pin":
		report(line, "the PIN does not belong in the exam file; the proctor enters it when importing the exam")
	case "calculator":
		s.calculator(line, value, report)
	default:
		return false
	}
	return true
}

// window reads opens_at or closes_at: a date and time with its offset.
func (s *settings) window(line int, key, value string, report func(int, string, ...any)) {
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		report(line, "%s must be a date and time with its offset, such as 2026-10-20T08:00:00-06:00", key)
		return
	}
	if key == "opens_at" {
		s.exam.OpensAt = &at
	} else {
		s.exam.ClosesAt = &at
	}
}

// calculator reads the calculator key, and reports each problem of its value with the key's line.
func (s *settings) calculator(line int, value string, report func(int, string, ...any)) {
	calculator, problems := parseCalculatorValue(value)
	for _, problem := range problems {
		report(line, "calculator: %s", problem)
	}
	if len(problems) == 0 {
		s.exam.Tools = &calc.Tools{Version: 1, Calculator: calculator}
	}
}

// requireBasics reports a missing title or duration, which every kind of exam needs.
func (s *settings) requireBasics(seen map[string]bool, report func(int, string, ...any)) {
	if strings.TrimSpace(s.exam.Title) == "" {
		report(1, "the front matter must set a title")
	}
	if !seen["duration"] {
		report(1, "the front matter must set a duration, such as duration: 80m")
	}
}

func unquote(value string) (string, error) {
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') {
		if value[len(value)-1] != value[0] {
			return "", fmt.Errorf("the quoted value is not closed")
		}
		if value[0] == '\'' {
			return value[1 : len(value)-1], nil
		}
		unquoted, err := strconv.Unquote(value)
		if err != nil {
			return "", fmt.Errorf("the quoted value is not valid")
		}
		return unquoted, nil
	}
	return value, nil
}

// wholeSeconds turns a duration like 80m into whole seconds.
func wholeSeconds(value string) (int64, bool) {
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 || duration%time.Second != 0 {
		return 0, false
	}
	return int64(duration / time.Second), true
}

// parseCalculatorValue reads the calculator key's value (D9): the bare key, or comma-separated setting=value
// pairs whose list values sit in brackets, so a list's own commas do not split the pairs. It returns one
// problem per mistake, for the caller to report with the key's line.
func parseCalculatorValue(value string) (*calc.Calculator, []string) {
	if strings.TrimSpace(value) == "" {
		// The bare key turns the calculator on with the defaults.
		return &calc.Calculator{Enabled: true}, nil
	}
	var problems []string
	result := &calc.Calculator{Enabled: true}
	seen := map[string]bool{}
	for _, pair := range splitSettings(value) {
		setting, rest, found := strings.Cut(pair, "=")
		setting, rest = strings.TrimSpace(setting), strings.TrimSpace(rest)
		if !found || setting == "" || rest == "" {
			problems = append(problems, fmt.Sprintf("%q is not a setting=value pair such as angle=rad", strings.TrimSpace(pair)))
			continue
		}
		if seen[setting] {
			problems = append(problems, fmt.Sprintf("%s is set twice", setting))
			continue
		}
		seen[setting] = true
		problems = append(problems, applyCalculatorSetting(result, setting, rest)...)
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return result, nil
}

// applyCalculatorSetting applies one setting=value pair of the calculator key to result, or returns its problems.
func applyCalculatorSetting(result *calc.Calculator, setting, rest string) []string {
	switch setting {
	case "mode":
		names, problems := modeSetting.read(rest)
		if len(problems) > 0 {
			return problems
		}
		result.Modes = names
	case "angle":
		if !calc.AngleModeKnown(rest) {
			return []string{fmt.Sprintf("angle must be deg, rad or user, not %q", rest)}
		}
		result.AngleMode = rest
	case "disabled":
		names, problems := disabledSetting.read(rest)
		if len(problems) > 0 {
			return problems
		}
		result.DisabledFunctions = names
	default:
		return []string{fmt.Sprintf("unknown setting %q; the settings are mode, angle and disabled", setting)}
	}
	return nil
}

// listSetting is a calculator setting whose value is a list of names, or a single name: which names it knows, and the words of
// its problems.
type listSetting struct {
	known func(string) bool
	// notList and unknown are formats, for the value that is not a list and for a name it does not know.
	notList, empty, unknown string
}

var (
	modeSetting = listSetting{
		known:   calc.ModeKnown,
		notList: "mode=%s is not a list such as mode=[scientific, neural] or a single mode",
		empty:   "the mode list is empty; use mode=[scientific] or leave mode out for scientific alone",
		unknown: "mode=[…] names no mode %q",
	}
	disabledSetting = listSetting{
		known:   calc.RegistryHas,
		notList: "disabled=%s is not a list such as disabled=[softmax] or a single name",
		empty:   "the disabled list is empty; leave disabled out when nothing is disabled",
		unknown: "disabled=[…] names nothing in the registry: %q",
	}
)

// read returns the names of the setting's value, or its problems: one for a value that is not a list or is empty, and one for
// each name the setting does not know.
func (l listSetting) read(rest string) ([]string, []string) {
	names, ok := listValue(rest)
	if !ok {
		return nil, []string{fmt.Sprintf(l.notList, rest)}
	}
	if len(names) == 0 {
		return nil, []string{l.empty}
	}
	var problems []string
	for _, name := range names {
		if !l.known(name) {
			problems = append(problems, fmt.Sprintf(l.unknown, name))
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return names, nil
}

// splitSettings splits a calculator value on the commas that separate its setting=value pairs, skipping the
// commas inside a bracketed list.
func splitSettings(value string) []string {
	var pairs []string
	depth, start := 0, 0
	for i, r := range value {
		switch {
		case r == '[':
			depth++
		case r == ']' && depth > 0:
			depth--
		case r == ',' && depth == 0:
			pairs = append(pairs, value[start:i])
			start = i + 1
		}
	}
	pairs = append(pairs, value[start:])
	// Drop pieces that are only whitespace, so a trailing comma is not an error of its own.
	return slices.DeleteFunc(pairs, func(pair string) bool { return strings.TrimSpace(pair) == "" })
}

// listValue reads a setting's value: a single bare token, or a bracketed, comma-separated list. ok is false when
// the brackets do not close.
func listValue(value string) ([]string, bool) {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "[") {
		return []string{value}, true
	}
	if !strings.HasSuffix(value, "]") {
		return nil, false
	}
	var names []string
	for _, name := range strings.Split(value[1:len(value)-1], ",") {
		name = strings.TrimSpace(name)
		if name != "" {
			names = append(names, name)
		}
	}
	return names, true
}

// lineOf converts a byte offset in the body into a line of the file.
func lineOf(body []byte, offset, frontLines int) int {
	offset = min(max(offset, 0), len(body))
	return frontLines + bytes.Count(body[:offset], []byte("\n")) + 1
}
