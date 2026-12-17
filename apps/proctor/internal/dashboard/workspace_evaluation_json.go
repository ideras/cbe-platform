package dashboard

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

type evaluationReport struct {
	Student  evaluationStudent   `json:"student"`
	Exam     evaluationExam      `json:"exam"`
	Sections []evaluationSection `json:"sections"`
}

type evaluationStudent struct {
	Name          string  `json:"name"`
	CanvasID      *int64  `json:"canvas_id"`
	AccountNumber *string `json:"account_number"`
	Gender        *string `json:"gender"`
}

type evaluationExam struct {
	Course          string   `json:"course"`
	Name            *string  `json:"name"`
	Description     *string  `json:"description"`
	Period          *string  `json:"period"`
	Score           float64  `json:"score"`
	TotalPoints     float64  `json:"total_points"`
	PromotedScore   *float64 `json:"promoted_score"`
	PromotionReason *string  `json:"promotion_reason"`
}

type evaluationCriterion struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Score       float64 `json:"score"`
	TotalPoints float64 `json:"total_points"`
}

type evaluationSection struct {
	Type string `json:"type"`
	evaluationCriterion
	Details   []EvaluationDetail   `json:"details"`
	Sections  []evaluationSection  `json:"sections"`
	Exercises []evaluationExercise `json:"exercises"`
}

type evaluationExercise struct {
	Type string `json:"type"`
	evaluationCriterion
	Details        []EvaluationDetail   `json:"details"`
	Bonus          bool                 `json:"bonus"`
	Exercises      []evaluationExercise `json:"exercises"`
	EvaluatedItems []evaluationItem     `json:"evaluated_items"`
}

type evaluationItem struct {
	evaluationCriterion
	Comment        string             `json:"comment"`
	Details        []EvaluationDetail `json:"details"`
	EvaluatedItems []evaluationItem   `json:"evaluated_items"`
}

// EvaluationDetail is a block shown below the comment: "text", "code", "output" or "note".
type EvaluationDetail struct {
	Kind string  `json:"kind"`
	Text string  `json:"text"`
	Lang *string `json:"lang,omitempty"` // only of "code"; null when unknown
	Tone *string `json:"tone,omitempty"` // only of "note": "info", "warning" or "error"
}

// MarshalJSON writes lang on every block of code, also when it is null: the format requires the key there.
func (d EvaluationDetail) MarshalJSON() ([]byte, error) {
	type fields EvaluationDetail
	if d.Kind != "code" {
		return json.Marshal(fields(d))
	}
	return json.Marshal(struct {
		fields
		Lang *string `json:"lang"`
	}{fields(d), d.Lang})
}

// maxRunErrors is how many bytes of a run's standard error a report shows.
const maxRunErrors = 16 << 10

// needsRunErrors says whether a report shows what the run printed on its standard error: when some TODO did not pass, and the grade program
// wrote the details of none. One that writes them, even of a single TODO, has put there what the student reads of these errors.
func needsRunErrors(run Grading) bool {
	if slices.ContainsFunc(run.Results, func(result GradingResult) bool { return result.Details != nil }) {
		return false
	}
	return slices.ContainsFunc(run.Results, func(result GradingResult) bool { return result.Known && !result.Passed })
}

// runErrorDetails is what the run printed on its standard error, as it was printed and cut at maxRunErrors. A grade program often writes
// the compiler's errors there and only a sentence in the log. It is not read in any way: it is the whole run's, so the report has it
// once, for all the TODOs together.
func runErrorDetails(run Grading) []EvaluationDetail {
	printed, cut := strings.TrimRight(run.Stderr, " \t\r\n"), run.StderrTruncated
	if !needsRunErrors(run) || strings.TrimSpace(printed) == "" {
		return []EvaluationDetail{}
	}
	if len(printed) > maxRunErrors {
		printed, cut = strings.ToValidUTF8(printed[:maxRunErrors], ""), true
		// End with a whole line, unless the last one is very long.
		if end := strings.LastIndexByte(printed, '\n'); end > maxRunErrors/2 {
			printed = printed[:end]
		}
	}
	if cut {
		printed += "\n" + outputCut
	}
	return []EvaluationDetail{
		{Kind: "text", Text: "Errores que imprimió el calificador (de todos los ejercicios):"},
		{Kind: "output", Text: printed},
	}
}

// Workspace rubrics are flat. Each TODO is one evaluated item in a single exercise.
func renderStudentEvaluationJSON(exam ExamEntry, student Student, gradings WorkspaceGradings, run Grading, ticked map[string]bool) ([]byte, error) {
	report := evaluationReport{
		Student:  evaluationStudent{Name: student.Name},
		Exam:     evaluationExam{Course: exam.ClassName},
		Sections: []evaluationSection{},
	}
	if id, err := strconv.ParseInt(strings.TrimSpace(gradings.CanvasID), 10, 64); err == nil && id >= 0 {
		report.Student.CanvasID = &id
	}
	if student.Account != "" {
		report.Student.AccountNumber = &student.Account
	}
	if exam.Title != "" {
		report.Exam.Name = &exam.Title
	}

	items := make([]evaluationItem, 0, len(gradings.Todos))
	for _, row := range studentEvaluationRows(gradings.Todos, run, ticked) {
		item := evaluationItem{
			evaluationCriterion: evaluationCriterion{Name: row.todo.ID, Description: row.todo.Text},
			Comment:             row.verdict + ". Marked as done: " + row.tick + ".",
			Details:             reportDetails(row),
			EvaluatedItems:      []evaluationItem{},
		}
		if row.earned != nil {
			item.Score = *row.earned
		}
		if row.todo.Points != nil {
			item.TotalPoints = *row.todo.Points
		} else {
			item.Comment += " No maximum points were specified."
		}
		report.Exam.Score += item.Score
		report.Exam.TotalPoints += item.TotalPoints
		items = append(items, item)
	}
	// Prefer the recorded rubric totals, including zero. Older runs may only have item scores.
	if run.Points != nil {
		report.Exam.Score = *run.Points
	}
	if run.Max != nil {
		report.Exam.TotalPoints = *run.Max
	}
	if len(items) > 0 {
		exercise := evaluationExercise{
			Type:                "exercise",
			evaluationCriterion: evaluationCriterion{Name: "Workspace TODOs", Description: "TODO items in exam order.", Score: report.Exam.Score, TotalPoints: report.Exam.TotalPoints},
			Details:             runErrorDetails(run),
			Exercises:           []evaluationExercise{}, EvaluatedItems: items,
		}
		report.Sections = []evaluationSection{{
			Type:                "section",
			evaluationCriterion: evaluationCriterion{Name: "Grader feedback", Description: "Evaluation of the submitted workspace.", Score: report.Exam.Score, TotalPoints: report.Exam.TotalPoints},
			Details:             []EvaluationDetail{},
			Sections:            []evaluationSection{}, Exercises: []evaluationExercise{exercise},
		}}
	}
	return json.MarshalIndent(report, "", "  ")
}
