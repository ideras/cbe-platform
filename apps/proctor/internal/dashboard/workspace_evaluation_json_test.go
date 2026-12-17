package dashboard

import (
	"encoding/json"
	"strings"
	"testing"
)

// jsonField walks a decoded JSON document and fails the test when a key is missing.
// The spec requires unavailable fields to be present as null, never omitted.
func jsonField(t *testing.T, doc map[string]any, path ...string) any {
	t.Helper()
	node := any(doc)
	for _, key := range path {
		object, ok := node.(map[string]any)
		if !ok {
			t.Fatalf("%v: expected an object at %q, got %T", path, key, node)
		}
		node, ok = object[key]
		if !ok {
			t.Fatalf("%v: missing key %q; the spec requires unavailable fields to be null", path, key)
		}
	}
	return node
}

func jsonNumber(t *testing.T, value any) float64 {
	t.Helper()
	number, ok := value.(float64)
	if !ok {
		t.Fatalf("expected a number, got %T (%v)", value, value)
	}
	return number
}

// jsonDetails is a node's details blocks. The spec requires the array on every section, exercise and item, empty when there are none.
func jsonDetails(t *testing.T, node map[string]any) []any {
	t.Helper()
	details, ok := jsonField(t, node, "details").([]any)
	if !ok {
		t.Fatalf("details = %v, want an array", node["details"])
	}
	return details
}

func TestStudentEvaluationJSONConformsToSpec(t *testing.T) {
	exam := ExamEntry{ID: "exam-1", ClassName: "Computer Science", Title: "Compiler Lab"}
	student := Student{Account: "977183", Name: "Sam & Lee"}
	gradings := WorkspaceGradings{
		CanvasID: "32463",
		Todos: []GradingTodo{
			{ID: "parse", Text: "Parse input", Points: new(5.0)},
			{ID: "format", Text: "Format output"},
		},
	}
	run := Grading{SubmissionID: 42, Confirmed: true, Points: new(6.256), Max: new(14.0), Results: []GradingResult{
		{TodoID: "parse", Known: true, Passed: true, Points: 5, Log: "Uno: OK\nDos: OK"},
		{TodoID: "format", Known: true, Points: 1.256},
	}}
	raw, err := renderStudentEvaluationJSON(exam, student, gradings, run, map[string]bool{"parse": true})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("output does not parse as JSON: %v\n%s", err, raw)
	}

	// Student: canvas_id and account_number available, gender unavailable but present as null.
	studentField := jsonField(t, doc, "student").(map[string]any)
	if name, _ := studentField["name"].(string); name != "Sam & Lee" {
		t.Fatalf("student.name = %v, want Sam & Lee", name)
	}
	if id := jsonNumber(t, jsonField(t, studentField, "canvas_id")); id != 32463 {
		t.Fatalf("student.canvas_id = %v, want 32463", id)
	}
	if account, _ := jsonField(t, studentField, "account_number").(string); account != "977183" {
		t.Fatalf("student.account_number = %v, want 977183", account)
	}
	if gender := jsonField(t, studentField, "gender"); gender != nil {
		t.Fatalf("student.gender = %v, want null", gender)
	}

	// Exam: the original rubric score is preserved, promotion fields null.
	if course, _ := jsonField(t, doc, "exam", "course").(string); course != "Computer Science" {
		t.Fatalf("exam.course = %v, want Computer Science", course)
	}
	if name, _ := jsonField(t, doc, "exam", "name").(string); name != "Compiler Lab" {
		t.Fatalf("exam.name = %v, want Compiler Lab", name)
	}
	if got := jsonNumber(t, jsonField(t, doc, "exam", "score")); got != 6.256 {
		t.Fatalf("exam.score = %v, want the rubric score 6.256", got)
	}
	if got := jsonNumber(t, jsonField(t, doc, "exam", "total_points")); got != 14 {
		t.Fatalf("exam.total_points = %v, want 14", got)
	}
	if promoted := jsonField(t, doc, "exam", "promoted_score"); promoted != nil {
		t.Fatalf("exam.promoted_score = %v, want null", promoted)
	}
	if reason := jsonField(t, doc, "exam", "promotion_reason"); reason != nil {
		t.Fatalf("exam.promotion_reason = %v, want null", reason)
	}

	// Hierarchy: section > exercise > evaluated_items, with type discriminators.
	sections, ok := jsonField(t, doc, "sections").([]any)
	if !ok || len(sections) != 1 {
		t.Fatalf("sections = %v, want exactly one section", doc["sections"])
	}
	section, _ := sections[0].(map[string]any)
	if section["type"] != "section" {
		t.Fatalf("section.type = %v, want section", section["type"])
	}
	if details := jsonDetails(t, section); len(details) != 0 {
		t.Fatalf("section.details = %v, want []", details)
	}
	if _, hasExercises := section["sections"].([]any); !hasExercises {
		t.Fatal("section.sections is missing; the spec requires the key even when empty")
	}
	exercises, ok := section["exercises"].([]any)
	if !ok || len(exercises) != 1 {
		t.Fatalf("section.exercises = %v, want exactly one exercise", section["exercises"])
	}
	exercise, _ := exercises[0].(map[string]any)
	if exercise["type"] != "exercise" {
		t.Fatalf("exercise.type = %v, want exercise", exercise["type"])
	}
	if details := jsonDetails(t, exercise); len(details) != 0 {
		t.Fatalf("exercise.details = %v, want []", details)
	}
	if bonus := jsonField(t, exercise, "bonus"); bonus != false {
		t.Fatalf("exercise.bonus = %v, want false", bonus)
	}
	items, ok := exercise["evaluated_items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("exercise.evaluated_items = %v, want two items", exercise["evaluated_items"])
	}
	first, _ := items[0].(map[string]any)
	if first["name"] != "parse" || first["description"] != "Parse input" {
		t.Fatalf("item[0] name/description = %v/%v", first["name"], first["description"])
	}
	if got := jsonNumber(t, first["score"]); got != 5 {
		t.Fatalf("item[0].score = %v, want 5", got)
	}
	if got := jsonNumber(t, first["total_points"]); got != 5 {
		t.Fatalf("item[0].total_points = %v, want 5", got)
	}
	// comment is REQUIRED on every evaluated item, even without feedback.
	for i, rawItem := range items {
		item, _ := rawItem.(map[string]any)
		comment, ok := item["comment"].(string)
		if !ok || strings.TrimSpace(comment) == "" {
			t.Fatalf("item[%d].comment = %v; the spec requires a non-empty justification", i, item["comment"])
		}
		if _, ok := item["evaluated_items"].([]any); !ok {
			t.Fatalf("item[%d] is missing evaluated_items; the spec requires the key", i)
		}
	}
	// The comment is the short verdict; what the grader printed is only in the details.
	second, _ := items[1].(map[string]any)
	if first["comment"] != "Passed. Marked as done: Yes." {
		t.Fatalf("item[0].comment = %q, want only the verdict", first["comment"])
	}
	if second["comment"] != "Not passed. Marked as done: No. No maximum points were specified." {
		t.Fatalf("item[1].comment = %q, want only the verdict", second["comment"])
	}
	details := jsonDetails(t, first)
	if len(details) != 1 {
		t.Fatalf("item[0].details = %v, want one block", details)
	}
	if output, _ := details[0].(map[string]any); output["kind"] != "output" || output["text"] != "Uno: OK\nDos: OK" {
		t.Fatalf("item[0].details = %v, want the checks as output", details)
	}
	if details := jsonDetails(t, second); len(details) != 0 {
		t.Fatalf("item[1].details = %v, want [] without feedback", details)
	}
}

func TestStudentEvaluationJSONDetailsWhenNothingWasGraded(t *testing.T) {
	gradings := WorkspaceGradings{Todos: []GradingTodo{{ID: "parse", Text: "Parse input", Points: new(5.0)}}}
	// A result that is not one of the exam's TODOs is not reported, nor is its log.
	run := Grading{SubmissionID: 1, Results: []GradingResult{{TodoID: "parse", Log: "Uno: OK"}}}
	raw, err := renderStudentEvaluationJSON(ExamEntry{ID: "exam-1"}, Student{Name: "Sam"}, gradings, run, nil)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	var doc struct {
		Sections []struct {
			Exercises []struct {
				Items []map[string]any `json:"evaluated_items"`
			} `json:"exercises"`
		} `json:"sections"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("output does not parse as JSON: %v\n%s", err, raw)
	}
	item := doc.Sections[0].Exercises[0].Items[0]
	if details := jsonDetails(t, item); len(details) != 0 || item["comment"] != "No result. Marked as done: Not available." {
		t.Fatalf("item = %v, want no details", item)
	}
}

func TestStudentEvaluationJSONNullsForUnavailableFields(t *testing.T) {
	exam := ExamEntry{ID: "exam-1"}
	student := Student{Account: "", Name: "Sam"}
	gradings := WorkspaceGradings{CanvasID: "not-a-number", Todos: nil}
	run := Grading{SubmissionID: 1}
	raw, err := renderStudentEvaluationJSON(exam, student, gradings, run, nil)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("output does not parse as JSON: %v\n%s", err, raw)
	}
	if canvas := jsonField(t, doc, "student", "canvas_id"); canvas != nil {
		t.Fatalf("student.canvas_id = %v, want null for a non-numeric ID", canvas)
	}
	if account := jsonField(t, doc, "student", "account_number"); account != nil {
		t.Fatalf("student.account_number = %v, want null when unknown", account)
	}
	if name := jsonField(t, doc, "exam", "name"); name != nil {
		t.Fatalf("exam.name = %v, want null when untitled", name)
	}
	if score := jsonNumber(t, jsonField(t, doc, "exam", "score")); score != 0 {
		t.Fatalf("exam.score = %v, want 0", score)
	}
	if sections, ok := doc["sections"].([]any); !ok || len(sections) != 0 {
		t.Fatalf("sections = %v, want an empty array", doc["sections"])
	}
}

// What a run printed on its standard error is in the report as it was printed, once and above the TODOs, when some TODO did not pass.
func TestStudentEvaluationJSONShowsTheRunsErrorsAsPrinted(t *testing.T) {
	const printed = "[pila] In file included from /grading/tests/pila.cpp:3:\npila.hpp:7:5: error: ‘x’ was not declared\n    7 |     x = 1;\n      |     ^\n"
	failed := []GradingResult{{TodoID: "t1", Known: true, Passed: true}, {TodoID: "t2", Known: true, Log: "No compiló."}}
	long := strings.Repeat("a line of ñ\n", 3000)
	for _, test := range []struct {
		name string
		run  Grading
		want string // of the block of output; "" for no details
	}{
		{"as printed", Grading{Results: failed, Stderr: printed}, strings.TrimSuffix(printed, "\n")},
		{"cut by the server", Grading{Results: failed, Stderr: printed, StderrTruncated: true}, printed + outputCut},
		{"cut here, at the end of a line", Grading{Results: failed, Stderr: long}, long[:maxRunErrors/13*13] + outputCut},
		{"one endless line", Grading{Results: failed, Stderr: "a" + strings.Repeat("ñ", maxRunErrors)}, "a" + strings.Repeat("ñ", maxRunErrors/2-1) + "\n" + outputCut},
		{"nothing printed", Grading{Results: failed, Stderr: " \n"}, ""},
		{"every TODO passed", Grading{Results: failed[:1], Stderr: printed}, ""},
		{"the exam wrote the details of one TODO that failed, and not of the other", Grading{Results: []GradingResult{{TodoID: "t1", Known: true, Details: []EvaluationDetail{{Kind: "output", Text: "error: x"}}}, failed[1]}, Stderr: printed}, ""},
		{"the exam wrote an empty list", Grading{Results: []GradingResult{{TodoID: "t1", Known: true, Details: []EvaluationDetail{}}}, Stderr: printed}, ""},
		{"only what is not a TODO failed", Grading{Results: []GradingResult{failed[0], {TodoID: "zz"}}, Stderr: printed}, ""},
	} {
		raw, err := renderStudentEvaluationJSON(ExamEntry{}, Student{}, WorkspaceGradings{Todos: []GradingTodo{{ID: "t1"}, {ID: "t2"}}}, test.run, nil)
		if err != nil {
			t.Fatal(err)
		}
		var report evaluationReport
		if err := json.Unmarshal(raw, &report); err != nil {
			t.Fatal(err)
		}
		details := report.Sections[0].Exercises[0].Details
		if test.want == "" {
			if details == nil || len(details) != 0 {
				t.Errorf("%s: details = %+v, want an empty list", test.name, details)
			}
			continue
		}
		if len(details) != 2 || details[0].Kind != "text" || details[1].Kind != "output" || details[1].Text != test.want {
			t.Errorf("%s: details = %+v\nwant %s", test.name, details, test.want)
		}
	}
}
