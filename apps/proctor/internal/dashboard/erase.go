package dashboard

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// Erasing a finished workspace exam's student work: the server keeps the grades and removes the files, saved history and
// terminal recordings. It cannot be undone.

// eraseWait is how long an erasure may take: the server removes the files and containers before it answers.
const eraseWait = 5 * time.Minute

// ErasePreview is what erasing an exam's student work would meet: what stands in the way, what would go, and the grades
// that could not be had afterwards.
type ErasePreview struct {
	Published   bool  `json:"published"`
	Working     int   `json:"working"`
	Grading     int   `json:"grading"`
	Unsaved     int   `json:"unsaved"`
	Students    int   `json:"students"`
	Files       int   `json:"files"`
	Snapshots   int   `json:"snapshots"`
	Recordings  int   `json:"recordings"`
	Ungraded    int   `json:"ungraded"`
	Unconfirmed int   `json:"unconfirmed"`
	Bytes       int64 `json:"bytes"`
}

// Erased is what was done; Pending counts what the server could not remove yet and keeps trying.
type Erased struct {
	Students int   `json:"students"`
	Bytes    int64 `json:"bytes"`
	Pending  int   `json:"pending"`
}

func (p ErasePreview) valid() bool {
	return min(p.Working, p.Grading, p.Unsaved, p.Students, p.Files, p.Snapshots, p.Recordings, p.Ungraded, p.Unconfirmed) >= 0 && p.Bytes >= 0
}

// WorkspaceErasePreview reads what erasing the exam's student work would do.
func (s *Service) WorkspaceErasePreview(examID string) (ErasePreview, error) {
	ctx, base, token, link, err := s.linkState()
	if err != nil {
		return ErasePreview{}, err
	}
	if !validID(examID) {
		return ErasePreview{}, errors.New("Choose an exam.")
	}
	patient := *s.client
	patient.Timeout = max(patient.Timeout, time.Minute)
	var preview ErasePreview
	err = getJSON(ctx, &patient, base, token, http.MethodGet, "/admin/workspace/exam/"+examID+"/erase", nil, &preview)
	if errors.Is(err, errMissing) {
		return ErasePreview{}, errors.New("This server cannot erase student work. Update the server.")
	}
	if err != nil {
		return ErasePreview{}, err
	}
	if !preview.valid() {
		return ErasePreview{}, errors.New("The server's answer was invalid; nothing was erased.")
	}
	return preview, s.stillLinked(link)
}

// EraseWorkspaceExam erases the exam's student work. students is the number the proctor was shown and confirmed; the server
// refuses another number, and asks its own rules again.
func (s *Service) EraseWorkspaceExam(examID string, students int, confirmed bool) (Erased, error) {
	if !confirmed {
		return Erased{}, errors.New("Explicit confirmation is required; nothing was sent.")
	}
	if !validID(examID) || students <= 0 {
		return Erased{}, errors.New("Invalid exam selection; nothing was sent.")
	}
	ctx, base, token, err := s.beginAdmin()
	if err != nil {
		return Erased{}, err
	}
	defer s.endAction()
	body, err := json.Marshal(map[string]int{"students": students})
	if err != nil {
		return Erased{}, errors.New("Cannot encode request.")
	}
	patient := *s.client
	patient.Timeout = max(patient.Timeout, eraseWait)
	var erased Erased
	if err := adminSend(ctx, &patient, base, token, http.MethodPost, "/admin/workspace/exam/"+examID+"/erase", "application/json", body, &erased); err != nil {
		if refused(err, http.StatusConflict) {
			return Erased{}, errors.New("The exam changed since you were shown it, so nothing was erased. Open the window again.")
		}
		if definite(err) {
			return Erased{}, err
		}
		return Erased{}, errors.New(err.Error() + " Look at the exam list before erasing again.")
	}
	if erased.Students != students || erased.Bytes < 0 || erased.Pending < 0 {
		return Erased{}, errors.New("The server's answer was invalid. Look at the exam list to see whether the work was erased.")
	}
	return erased, nil
}
