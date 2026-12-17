// Package gradeoutput reads what the grade program of a workspace exam prints (docs/workspace-format.md, "The grade program"). The exam
// server reads a run's output with it, and examc -grade a teacher's own try, so that both take the same and say the same of the rest.
package gradeoutput

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	// MaxLog is the most of a TODO's log that is kept, in bytes.
	MaxLog = 8 << 10
	// MaxDetails is how many blocks of details a TODO may have, MaxDetailsText the bytes of their text together, and maxLang those of the
	// name of a language. Details past them are left out, not cut: a cut block would say something else.
	MaxDetails     = 50
	MaxDetailsText = 16 << 10
	maxLang        = 32
)

// Todo is a TODO item of the exam: its ID, and what it is worth (nil when it has no points).
type Todo struct {
	ID     string
	Points *float64
}

// Result is what grade said of one TODO. Known is false for a key of the output that is not a TODO of the exam.
type Result struct {
	TodoID string
	Known  bool
	Passed bool
	Points float64
	Log    string
	// Details are the blocks the student reads, as grade wrote them. nil when it wrote none: the report is then made from the log. An empty
	// list is grade saying that there is nothing to add.
	Details []Detail
	// DetailsProblem says why the details that grade wrote were left out.
	DetailsProblem string
}

// Detail is a block of the evaluation report: "text", "code", "output" or "note".
type Detail struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
	Lang string `json:"lang,omitempty"` // only of "code"; empty when grade did not say
	Tone string `json:"tone,omitempty"` // only of "note": "info", "warning" or "error"
}

// Parse reads what grade printed: one JSON object whose keys are TODO IDs and whose values are
// {"passed": true|false, "points": number, "log": text, "details": blocks}. It says what is wrong with anything else, in words a teacher can act on:
// nothing but the JSON may be on standard output (noise belongs on standard error), "passed" is required, and points are numbers
// that are not negative. A TODO's points are capped at what it is worth. A key that is not a TODO of the exam is kept and said so
// (Known false) and does not count; a TODO the output does not mention has no result. It returns the results, the points of the TODOs
// graded, and the points the TODOs are worth together (nil when none has points).
func Parse(output string, todos []Todo) ([]Result, float64, *float64, error) {
	raw, err := decode(output)
	if err != nil {
		return nil, 0, nil, err
	}
	byID := map[string]Todo{}
	var max float64
	anyPoints := false
	for _, todo := range todos {
		byID[todo.ID] = todo
		if todo.Points != nil {
			max += *todo.Points
			anyPoints = true
		}
	}
	var results []Result
	var points float64
	for _, id := range slices.Sorted(maps.Keys(raw)) {
		todo, known := byID[id]
		result, err := read(id, raw[id], todo, known)
		if err != nil {
			return nil, 0, nil, err
		}
		if known {
			points += result.Points
		}
		results = append(results, result)
	}
	if !anyPoints {
		return results, points, nil, nil
	}
	return results, points, &max, nil
}

// decode reads what grade printed as one JSON object and nothing else, keyed by what it graded.
func decode(output string) (map[string]json.RawMessage, error) {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return nil, errors.New("grade printed nothing on standard output; it must print one JSON object")
	}
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	var raw map[string]json.RawMessage
	if err := decoder.Decode(&raw); err != nil {
		return nil, fmt.Errorf("what grade printed is not one JSON object: %v (anything else on standard output, such as the output of make, spoils it: print that to standard error)", err)
	}
	if decoder.More() {
		return nil, errors.New("grade printed something after its JSON object; nothing else may be on standard output")
	}
	return raw, nil
}

// read reads the result grade printed for id: todo is the exam's TODO item of that ID, when known says there is one.
// A passed TODO with no points gets what it is worth, and points past that are cut to it, with a line in the log that says so.
func read(id string, raw json.RawMessage, todo Todo, known bool) (Result, error) {
	var item struct {
		Passed  *bool           `json:"passed"`
		Points  *float64        `json:"points"`
		Log     *string         `json:"log"`
		Details json.RawMessage `json:"details"`
	}
	if err := json.Unmarshal(raw, &item); err != nil || item.Passed == nil {
		return Result{}, fmt.Errorf("the result of %q is not {\"passed\": true or false, \"points\": a number, \"log\": text}", truncate(id, 40))
	}
	result := Result{TodoID: id, Known: known, Passed: *item.Passed}
	switch {
	case item.Points != nil:
		if math.IsNaN(*item.Points) || math.IsInf(*item.Points, 0) || *item.Points < 0 {
			return Result{}, fmt.Errorf("the points of %q are not a number that is zero or more", truncate(id, 40))
		}
		result.Points = *item.Points
	case result.Passed && known && todo.Points != nil:
		result.Points = *todo.Points
	}
	if item.Log != nil {
		result.Log = *item.Log
	}
	if known && todo.Points != nil && result.Points > *todo.Points {
		result.Log = strings.TrimRight(result.Log, "\n") + fmt.Sprintf("\n(the points were %g; this TODO is worth %g, so %g are counted)", result.Points, *todo.Points, *todo.Points)
		result.Points = *todo.Points
	}
	result.Log = cutLog(result.Log)
	result.Details, result.DetailsProblem = readDetails(item.Details)
	return result, nil
}

// readDetails reads the blocks grade wrote for the student. They only decide how a report looks, so a mistake in them does not fail the
// run: they are left out, and the problem says why.
func readDetails(raw json.RawMessage) (details []Detail, problem string) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, ""
	}
	var blocks []Detail
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil, `"details" is not a list of blocks such as {"kind": "output", "text": "…"}`
	}
	if len(blocks) > MaxDetails {
		return nil, fmt.Sprintf(`"details" has %d blocks; it may have %d`, len(blocks), MaxDetails)
	}
	size := 0
	for i := range blocks {
		if problem := blocks[i].check(); problem != "" {
			return nil, fmt.Sprintf(`block %d of "details" %s`, i+1, problem)
		}
		size += len(blocks[i].Text)
	}
	if size > MaxDetailsText {
		return nil, fmt.Sprintf(`the text of "details" is %d bytes; it may be %d`, size, MaxDetailsText)
	}
	return blocks, ""
}

// check says what is wrong with a block, or drops what its kind does not have.
func (d *Detail) check() string {
	if strings.TrimSpace(d.Text) == "" {
		return `has no "text"`
	}
	switch d.Kind {
	case "text", "output":
		d.Lang, d.Tone = "", ""
	case "code":
		if len(d.Lang) > maxLang {
			return fmt.Sprintf(`has a "lang" of more than %d bytes`, maxLang)
		}
		d.Tone = ""
	case "note":
		if d.Tone != "info" && d.Tone != "warning" && d.Tone != "error" {
			return fmt.Sprintf(`is a note with the "tone" %q; it is info, warning or error`, truncate(d.Tone, 40))
		}
		d.Lang = ""
	default:
		return fmt.Sprintf(`has the "kind" %q; it is text, code, output or note`, truncate(d.Kind, 40))
	}
	return ""
}

// cutLog keeps the first MaxLog bytes of a TODO's log, whole characters, and says it cut.
func cutLog(log string) string {
	if len(log) <= MaxLog {
		return log
	}
	cut := log[:MaxLog]
	for !utf8.ValidString(cut) && len(cut) > 0 {
		cut = cut[:len(cut)-1]
	}
	return cut + "\n… (the log was cut here)"
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
