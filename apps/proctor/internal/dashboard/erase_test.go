package dashboard

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// eraseTestService is a connected dashboard over a server that answers with serve.
func eraseTestService(t *testing.T, serve http.HandlerFunc) *Service {
	t.Helper()
	server := httptest.NewServer(serve)
	t.Cleanup(server.Close)
	return &Service{client: server.Client(), connection: context.Background(), token: secret, link: 1,
		view: View{Connected: true, Server: server.URL}}
}

func TestErasingStudentWorkSendsTheConfirmedCount(t *testing.T) {
	var sent []string
	answer := func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		sent = append(sent, req.Method+" "+req.URL.Path+" "+string(body))
		switch {
		case req.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"students":2,"files":5,"snapshots":7,"recordings":1,"ungraded":1,"bytes":900}`)
		case strings.Contains(string(body), `"students":2`):
			_, _ = io.WriteString(w, `{"students":2,"bytes":900,"pending":0}`)
		default:
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"error":"the students with work are not the ones you confirmed; nothing was changed"}`)
		}
	}
	s := eraseTestService(t, answer)
	preview, err := s.WorkspaceErasePreview(examID)
	if err != nil || preview.Students != 2 || preview.Ungraded != 1 || preview.Bytes != 900 {
		t.Fatalf("preview = %+v, %v", preview, err)
	}
	if _, err := s.EraseWorkspaceExam(examID, 2, false); err == nil || len(sent) != 1 {
		t.Fatalf("erasing without confirmation: %v (%v)", err, sent)
	}
	if _, err := s.EraseWorkspaceExam(examID, 3, true); err == nil || !strings.Contains(err.Error(), "nothing was erased") {
		t.Fatalf("another count: %v", err)
	}
	erased, err := s.EraseWorkspaceExam(examID, 2, true)
	if err != nil || erased.Students != 2 || erased.Bytes != 900 {
		t.Fatalf("erased = %+v, %v", erased, err)
	}
	want := "POST /admin/workspace/exam/" + examID + `/erase {"students":2}`
	if sent[len(sent)-1] != want {
		t.Fatalf("sent %q, want %q", sent[len(sent)-1], want)
	}
}

func TestAnOlderServerCannotErase(t *testing.T) {
	s := eraseTestService(t, http.NotFound)
	if _, err := s.WorkspaceErasePreview(examID); err == nil || !strings.Contains(err.Error(), "Update the server") {
		t.Fatalf("preview on an older server: %v", err)
	}
}
