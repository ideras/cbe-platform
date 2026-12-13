package dashboard

import (
	"errors"
	"net/http"
	"net/url"
)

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
	exam := room.Exam
	return exam == nil || validID(exam.ExamID) && len(exam.Title) <= 1024 && len(exam.ClassName) <= 1024 && exam.Needed >= 0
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
		return WorkspaceRoom{Uses: []RoomUse{}}, s.stillLinked(link)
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
	return room, nil
}
