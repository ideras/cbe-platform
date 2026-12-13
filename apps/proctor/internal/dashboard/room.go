package dashboard

import (
	"errors"
	"net/http"
	"net/url"
	"time"
)

// removalWait is how long the server has to answer a removal: it may copy a student's files first.
const removalWait = 150 * time.Second

// WorkspaceRoom is how much of the memory the server keeps for students' containers is in use, by what, and how many more
// workspaces fit. Supported is false for a server that does not say (an older release, or one without workspace exams).
type WorkspaceRoom struct {
	Supported bool `json:"supported"`
	// Known is false when the server could not ask its runner; Problem says why, and nothing else is filled in.
	Known       bool               `json:"known"`
	Problem     string             `json:"problem"`
	BudgetMB    int                `json:"budget_mb"`
	CommittedMB int                `json:"committed_mb"`
	MemoryMB    int                `json:"memory_mb"`
	Free        int                `json:"free"`
	Exam        *WorkspaceRoomExam `json:"exam"`
	Working     RoomShare          `json:"working"`
	Failed      RoomShare          `json:"failed"`
	Finished    RoomShare          `json:"finished"`
	Leftover    RoomShare          `json:"leftover"`
	Uses        []RoomUse          `json:"uses"`
	// Unused is empty for a server that does not remove containers from here.
	Unused []UnusedContainer `json:"unused"`
}

// UnusedContainer is a failed or left over container that holds memory. Kind is "leftover", "unstarted" (failed before the student got
// in), "worked" (failed after: its files are saved before it goes) or "retryable" (the student can still try again: it stays).
type UnusedContainer struct {
	Session   string `json:"session"`
	Kind      string `json:"kind"`
	ExamTitle string `json:"exam_title"`
	Account   string `json:"account_number"`
	Student   string `json:"student"`
	MemoryMB  int    `json:"memory_mb"`
}

// WorkspaceRemoval is what became of a container: Outcome is "removed", "saved" (removed after its files were saved) or "kept", and
// Reason says why it was kept.
type WorkspaceRemoval struct {
	Outcome string `json:"outcome"`
	Reason  string `json:"reason"`
}

// WorkspaceRoomExam is the exam the room is counted for, and how many students of its class may still want a workspace.
type WorkspaceRoomExam struct {
	ExamID    string `json:"exam_id"`
	Title     string `json:"title"`
	ClassName string `json:"class_name"`
	Needed    int    `json:"needed"`
}

// RoomShare is a number of containers and the memory they hold; RoomUse what one exam's containers hold.
type RoomShare struct {
	Containers int `json:"containers"`
	MemoryMB   int `json:"memory_mb"`
}
type RoomUse struct {
	ExamID    string `json:"exam_id"`
	Title     string `json:"title"`
	ClassName string `json:"class_name"`
	Working   int    `json:"working"`
	Failed    int    `json:"failed"`
	Finished  int    `json:"finished"`
	MemoryMB  int    `json:"memory_mb"`
}

func validRoom(room *WorkspaceRoom) bool {
	if !room.Known {
		return len(room.Problem) <= 1024
	}
	if room.BudgetMB < 0 || room.CommittedMB < 0 || room.MemoryMB <= 0 || room.Free < 0 || len(room.Uses) > 10000 {
		return false
	}
	for _, share := range []RoomShare{room.Working, room.Failed, room.Finished, room.Leftover} {
		if share.Containers < 0 || share.MemoryMB < 0 {
			return false
		}
	}
	for _, use := range room.Uses {
		if !validID(use.ExamID) || len(use.Title) > 1024 || len(use.ClassName) > 1024 || use.Working < 0 || use.Failed < 0 || use.Finished < 0 || use.MemoryMB < 0 {
			return false
		}
	}
	if len(room.Unused) > 10000 {
		return false
	}
	for _, unused := range room.Unused {
		if !validUnused(unused) {
			return false
		}
	}
	exam := room.Exam
	return exam == nil || validID(exam.ExamID) && len(exam.Title) <= 1024 && len(exam.ClassName) <= 1024 && exam.Needed >= 0
}

func validUnused(c UnusedContainer) bool {
	switch c.Kind {
	case "leftover", "unstarted", "worked", "retryable":
	default:
		return false
	}
	return validID(c.Session) && c.MemoryMB >= 0 && len(c.ExamTitle) <= 1024 && len(c.Account) <= 64 && len(c.Student) <= 1024
}

// RemoveWorkspaceContainer removes one failed or left over container. The server asks its own rule again, so one that a student may
// still use is kept and said to be.
func (s *Service) RemoveWorkspaceContainer(session string) (WorkspaceRemoval, error) {
	ctx, base, token, link, err := s.linkState()
	if err != nil {
		return WorkspaceRemoval{}, err
	}
	if !validID(session) {
		return WorkspaceRemoval{}, errors.New("Choose a container.")
	}
	patient := *s.client
	patient.Timeout = max(patient.Timeout, removalWait)
	var removal WorkspaceRemoval
	if err := getJSON(ctx, &patient, base, token, http.MethodPost, "/admin/workspace/room/remove", map[string]string{"session": session}, &removal); err != nil {
		return WorkspaceRemoval{}, err
	}
	if err := s.stillLinked(link); err != nil {
		return WorkspaceRemoval{}, err
	}
	switch removal.Outcome {
	case "removed", "saved", "kept":
	default:
		return WorkspaceRemoval{}, errors.New("Invalid workspace removal response.")
	}
	if len(removal.Reason) > 1024 {
		return WorkspaceRemoval{}, errors.New("Invalid workspace removal response.")
	}
	return removal, nil
}

// WorkspaceRoom reads the room for workspaces, for the exam named or, with "", for the published one. The server asks its runner to
// answer, so it is not part of the polling of the view.
func (s *Service) WorkspaceRoom(examID string) (WorkspaceRoom, error) {
	ctx, base, token, link, err := s.linkState()
	if err != nil {
		return WorkspaceRoom{}, err
	}
	path := "/admin/workspace/room"
	if examID != "" {
		if !validID(examID) {
			return WorkspaceRoom{}, errors.New("Choose an exam.")
		}
		path += "?exam=" + url.QueryEscape(examID)
	}
	var room WorkspaceRoom
	err = getJSON(ctx, s.client, base, token, http.MethodGet, path, nil, &room)
	if errors.Is(err, errMissing) {
		return WorkspaceRoom{Uses: []RoomUse{}, Unused: []UnusedContainer{}}, s.stillLinked(link)
	}
	if err != nil {
		return WorkspaceRoom{}, err
	}
	if err := s.stillLinked(link); err != nil {
		return WorkspaceRoom{}, err
	}
	if !validRoom(&room) {
		return WorkspaceRoom{}, errors.New("Invalid workspace room response.")
	}
	room.Supported = true
	if room.Uses == nil {
		room.Uses = []RoomUse{}
	}
	if room.Unused == nil {
		room.Unused = []UnusedContainer{}
	}
	return room, nil
}
