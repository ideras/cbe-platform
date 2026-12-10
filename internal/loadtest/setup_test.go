package loadtest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// adminServer answers the admin routes Setup uses, as the exam server does unless told otherwise, and keeps what it was sent.
type adminServer struct {
	mu       sync.Mutex
	answers  map[string]adminAnswer // by method and path ("POST /admin/classes")
	requests []adminRequest
}

type adminAnswer struct {
	status int
	body   string
}

type adminRequest struct {
	method, path, query, contentType, authorization string
	body                                            string
	form                                            map[string]string
}

func newAdminServer(t *testing.T, change map[string]adminAnswer) (*httptest.Server, *adminServer) {
	a := &adminServer{answers: map[string]adminAnswer{
		"POST /admin/classes":                 {201, `{"class":{"class_id":"c1"}}`},
		"POST /admin/class/c1/workspace-exam": {201, `{"exam_id":"e1"}`},
		"GET /admin/exams":                    {200, `{"current_exam_id":"old"}`},
		"POST /admin/exam/e1/publish":         {200, `{}`},
	}}
	for key, answer := range change {
		a.answers[key] = answer
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request := adminRequest{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, contentType: r.Header.Get("Content-Type"),
			authorization: r.Header.Get("Authorization")}
		if strings.HasPrefix(request.contentType, "multipart/form-data") {
			request.form = map[string]string{}
			if err := r.ParseMultipartForm(1 << 20); err == nil {
				for name, values := range r.MultipartForm.Value {
					request.form[name] = values[0]
				}
			}
		} else {
			data, _ := io.ReadAll(r.Body)
			request.body = string(data)
		}
		a.mu.Lock()
		a.requests = append(a.requests, request)
		answer, ok := a.answers[r.Method+" "+r.URL.Path]
		a.mu.Unlock()
		if !ok {
			answer = adminAnswer{404, "no such route"}
		}
		w.WriteHeader(answer.status)
		_, _ = io.WriteString(w, answer.body)
	}))
	t.Cleanup(server.Close)
	return server, a
}

func (a *adminServer) taken() []adminRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]adminRequest(nil), a.requests...)
}

// loadPackage is a package examc compiled, with the files given.
func loadPackage(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestSetupMakesTheClassImportsTheExamAndPublishesIt(t *testing.T) {
	server, admin := newAdminServer(t, nil)
	dir := loadPackage(t, map[string]string{"document.json": `{"kind":"workspace","title":"Lab","pin":"x"}`, "starter.tar": "STARTER", "grading.tar": "GRADING"})
	id, err := Setup(context.Background(), server.URL, "admin-token", dir, "Load test", "1234", []string{"LT001", "LT002"}, 30*time.Minute)
	if err != nil || id != "e1" {
		t.Fatalf("Setup = %q, %v", id, err)
	}
	requests := admin.taken()
	if len(requests) != 4 {
		t.Fatalf("%d requests: %+v", len(requests), requests)
	}
	for _, r := range requests {
		if r.authorization != "Bearer admin-token" {
			t.Errorf("%s %s: Authorization %q", r.method, r.path, r.authorization)
		}
	}
	class := requests[0]
	wantCSV := "canvas_id,account_number,name,email,sis_user_id\n" +
		"1,LT001,Load test student 1,lt001@example.invalid,s1\n" +
		"2,LT002,Load test student 2,lt002@example.invalid,s2\n"
	if class.method != "POST" || class.path != "/admin/classes" || class.query != "name=Load+test" || class.contentType != "text/csv" || class.body != wantCSV {
		t.Errorf("the class: %+v", class)
	}
	exam := requests[1]
	if exam.method != "POST" || exam.path != "/admin/class/c1/workspace-exam" || exam.form["starter"] != "STARTER" || exam.form["grading"] != "GRADING" {
		t.Errorf("the exam: %+v", exam)
	}
	if _, ok := exam.form["image"]; ok {
		t.Error("the exam has an image, and the package has none")
	}
	var document map[string]any
	if err := json.Unmarshal([]byte(exam.form["document"]), &document); err != nil {
		t.Fatal(err)
	}
	if document["kind"] != "workspace" || document["title"] != "Load test" || document["pin"] != "1234" ||
		document["duration_seconds"] != float64(1800) || document["grace_seconds"] != float64(120) {
		t.Errorf("the document: %v", document)
	}
	if requests[2].method != "GET" || requests[2].path != "/admin/exams" {
		t.Errorf("the catalog: %+v", requests[2])
	}
	publish := requests[3]
	if publish.method != "POST" || publish.path != "/admin/exam/e1/publish" || publish.contentType != "application/json" ||
		publish.body != `{"allow_active":true,"expected_current":"old"}` {
		t.Errorf("the publication: %+v", publish)
	}
}

func TestSetupSaysWhereItStopped(t *testing.T) {
	good := map[string]string{"document.json": `{"kind":"workspace"}`, "starter.tar": "S"}
	long := strings.Repeat("x", 300)
	for _, c := range []struct {
		name    string
		change  map[string]adminAnswer
		files   map[string]string
		id      string
		message string
		missing bool // the error is a file that is not there
	}{
		{name: "the class is refused", change: map[string]adminAnswer{"POST /admin/classes": {400, long}},
			message: "making the class: POST /admin/classes?name=Load+test = 400: " + long[:200]},
		{name: "the class has no ID", change: map[string]adminAnswer{"POST /admin/classes": {201, `{}`}}, message: "the class's answer: <nil>: {}"},
		{name: "the class's answer is not JSON", change: map[string]adminAnswer{"POST /admin/classes": {201, `nope`}}, message: "the class's answer: invalid character"},
		{name: "no document", files: map[string]string{"starter.tar": "S"}, missing: true},
		{name: "a document that is not JSON", files: map[string]string{"document.json": "{", "starter.tar": "S"}, message: "unexpected end of JSON input"},
		{name: "no starter", files: map[string]string{"document.json": `{}`}, missing: true},
		{name: "the exam is refused", change: map[string]adminAnswer{"POST /admin/class/c1/workspace-exam": {400, "bad package"}},
			message: "importing the exam: POST /admin/class/c1/workspace-exam = 400: bad package"},
		{name: "the exam has no ID", change: map[string]adminAnswer{"POST /admin/class/c1/workspace-exam": {201, `{"exam_id":""}`}},
			message: `the exam's answer: <nil>: {"exam_id":""}`},
		{name: "the catalog cannot be read", change: map[string]adminAnswer{"GET /admin/exams": {500, "down"}}, id: "e1",
			message: "reading the exams: GET /admin/exams = 500: down"},
		{name: "the catalog is not JSON", change: map[string]adminAnswer{"GET /admin/exams": {200, "["}}, id: "e1", message: "the catalog's answer: "},
		{name: "the publication is refused", change: map[string]adminAnswer{"POST /admin/exam/e1/publish": {409, "conflict"}}, id: "e1",
			message: "publishing the exam: POST /admin/exam/e1/publish = 409: conflict"},
	} {
		t.Run(c.name, func(t *testing.T) {
			server, _ := newAdminServer(t, c.change)
			files := c.files
			if files == nil {
				files = good
			}
			id, err := Setup(context.Background(), server.URL, "token", loadPackage(t, files), "Load test", "1234", []string{"LT001"}, time.Minute)
			if id != c.id || err == nil {
				t.Fatalf("Setup = %q, %v; want %q and an error", id, err, c.id)
			}
			if c.missing {
				if !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("error %v, want a missing file", err)
				}
				return
			}
			if !strings.HasPrefix(err.Error(), c.message) {
				t.Errorf("error %q, want it to start with %q", err, c.message)
			}
		})
	}
}

func TestSetupSaysWhenTheServerCannotBeReached(t *testing.T) {
	dir := loadPackage(t, map[string]string{"document.json": `{}`, "starter.tar": "S"})
	if _, err := Setup(context.Background(), "http://[::1", "token", dir, "Load test", "1234", nil, time.Minute); err == nil ||
		!strings.HasPrefix(err.Error(), "making the class: ") {
		t.Errorf("an address that is not one: %v", err)
	}
	server := httptest.NewServer(http.NotFoundHandler())
	address := server.URL
	server.Close()
	if _, err := Setup(context.Background(), address, "token", dir, "Load test", "1234", nil, time.Minute); err == nil ||
		!strings.HasPrefix(err.Error(), "making the class: ") {
		t.Errorf("a server that is gone: %v", err)
	}
}
