package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"exam-platform/internal/domain"
	"exam-platform/internal/service"
)

// recordingShots is a screenshot service that keeps what it is asked to store.
type recordingShots struct{ uploads []recordedUpload }

type recordedUpload struct {
	token    string
	event    int64
	index    int
	clientAt *time.Time
	data     string
}

func (s *recordingShots) Upload(_ context.Context, token string, event int64, index int, clientAt *time.Time, image io.Reader) (service.ScreenshotResult, error) {
	data, err := io.ReadAll(image)
	if err != nil {
		return service.ScreenshotResult{}, err
	}
	s.uploads = append(s.uploads, recordedUpload{token, event, index, clientAt, string(data)})
	return service.ScreenshotResult{}, nil
}
func (*recordingShots) Get(context.Context, int64, bool) ([]byte, string, error) { return nil, "", nil }
func (*recordingShots) Purge(context.Context, string) (service.PurgeResult, error) {
	return service.PurgeResult{}, nil
}

type formPart struct{ name, contentType, value string }

func screenshotForm(t *testing.T, parts ...formPart) (string, []byte) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, p := range parts {
		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", fmt.Sprintf("form-data; name=%q", p.name))
		if p.contentType != "" {
			header.Set("Content-Type", p.contentType)
		}
		part, err := writer.CreatePart(header)
		if err != nil {
			t.Fatal(err)
		}
		part.Write([]byte(p.value))
	}
	writer.Close()
	return writer.FormDataContentType(), body.Bytes()
}

// postScreenshot sends a form to the upload handler as the session with token, or as no one when token is "".
func postScreenshot(shots ScreenshotAPI, token, contentType string, body []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/screenshot", bytes.NewReader(body))
	r.Header.Set("Content-Type", contentType)
	if token != "" {
		r = r.WithContext(context.WithValue(r.Context(), principalKey{}, service.Principal{Session: domain.Session{Token: token}}))
	}
	w := httptest.NewRecorder()
	screenshotUploadHandler(shots, slog.New(slog.DiscardHandler)).ServeHTTP(w, r)
	return w
}

func TestTheScreenshotFormIsReadIntoTheUpload(t *testing.T) {
	shots := &recordingShots{}
	kind, body := screenshotForm(t, formPart{"event_log_id", "", "42"}, formPart{"capture_index", "", "3"},
		formPart{"client_captured_at", "", "2026-12-07T10:00:00.5+01:00"}, formPart{"image", "image/jpeg", "the picture"})
	if w := postScreenshot(shots, "tok", kind, body); w.Code != 200 {
		t.Fatalf("upload = %d %s", w.Code, w.Body.String())
	}
	at := time.Date(2026, 12, 7, 9, 0, 0, 500_000_000, time.UTC)
	if len(shots.uploads) != 1 {
		t.Fatalf("uploads = %+v", shots.uploads)
	}
	got := shots.uploads[0]
	if got.token != "tok" || got.event != 42 || got.index != 3 || got.clientAt == nil || !got.clientAt.Equal(at) || got.clientAt.Location() != time.UTC || got.data != "the picture" {
		t.Fatalf("upload = %+v (at %v)", got, got.clientAt)
	}
	// The capture index and the application's own time are optional: the first capture, and no time.
	kind, body = screenshotForm(t, formPart{"image", "image/png", "png"}, formPart{"event_log_id", "", "7"})
	if w := postScreenshot(shots, "tok", kind, body); w.Code != 200 {
		t.Fatalf("upload = %d %s", w.Code, w.Body.String())
	}
	if got := shots.uploads[1]; got.event != 7 || got.index != 0 || got.clientAt != nil || got.data != "png" {
		t.Fatalf("upload = %+v", got)
	}
}

func TestAMalformedScreenshotFormIsRefusedBeforeTheUpload(t *testing.T) {
	image := formPart{"image", "image/png", "png"}
	event := formPart{"event_log_id", "", "42"}
	for _, test := range []struct {
		name    string
		parts   []formPart
		code    int
		message string
	}{
		{"five fields", []formPart{event, {"capture_index", "", "0"}, {"client_captured_at", "", "2026-12-07T10:00:00Z"}, image, {"note", "", "x"}}, 400, "invalid multipart screenshot"},
		{"a field twice", []formPart{event, event, image}, 400, "duplicate multipart field"},
		{"a field too long", []formPart{{"event_log_id", "", strings.Repeat("1", 129)}, image}, 413, "screenshot field too large"},
		{"an event that is not a number", []formPart{{"event_log_id", "", "x"}, image}, 400, "invalid event reference"},
		{"event zero", []formPart{{"event_log_id", "", "0"}, image}, 400, "invalid event reference"},
		{"a negative event", []formPart{{"event_log_id", "", "-3"}, image}, 400, "invalid event reference"},
		{"a negative capture index", []formPart{event, {"capture_index", "", "-1"}, image}, 400, "invalid capture index"},
		{"a capture time that is not one", []formPart{event, {"client_captured_at", "", "yesterday"}, image}, 400, "invalid diagnostic capture time"},
		{"a GIF", []formPart{event, {"image", "image/gif", "gif"}}, 415, "image must be PNG or JPEG"},
		{"an unknown field", []formPart{event, {"file_path", "", "../../evil"}, image}, 400, "unexpected multipart field"},
		{"no image", []formPart{event}, 400, "event_log_id and image are required"},
		{"no event", []formPart{image}, 400, "event_log_id and image are required"},
		{"an empty image", []formPart{event, {"image", "image/png", ""}}, 400, "event_log_id and image are required"},
	} {
		t.Run(test.name, func(t *testing.T) {
			shots := &recordingShots{}
			kind, body := screenshotForm(t, test.parts...)
			w := postScreenshot(shots, "tok", kind, body)
			var answer struct{ Error string }
			if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil || w.Code != test.code || answer.Error != test.message {
				t.Fatalf("= %d %s, want %d %q", w.Code, w.Body.String(), test.code, test.message)
			}
			if len(shots.uploads) != 0 {
				t.Fatalf("a refused form was uploaded: %+v", shots.uploads)
			}
		})
	}
	shots := &recordingShots{}
	if w := postScreenshot(shots, "tok", "application/json", []byte("{}")); w.Code != 415 || !strings.Contains(w.Body.String(), "Content-Type must be multipart/form-data") {
		t.Fatalf("not a form = %d %s", w.Code, w.Body.String())
	}
	kind, body := screenshotForm(t, event, image)
	if w := postScreenshot(shots, "", kind, body); w.Code != 401 || len(shots.uploads) != 0 {
		t.Fatalf("no session = %d %s", w.Code, w.Body.String())
	}
}
