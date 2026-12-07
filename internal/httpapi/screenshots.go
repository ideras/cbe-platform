package httpapi

import (
	"bytes"
	"context"
	"exam-platform/internal/service"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strconv"
	"time"
)

type ScreenshotAPI interface {
	Upload(context.Context, string, int64, int, *time.Time, io.Reader) (service.ScreenshotResult, error)
	Get(context.Context, int64, bool) ([]byte, string, error)
	Purge(context.Context, string) (service.PurgeResult, error)
}

func screenshotUploadHandler(images ScreenshotAPI, logger *slog.Logger) http.HandlerFunc {
	budget := make(chan struct{}, 2)
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := PrincipalFromContext(r.Context())
		if !ok {
			serviceError(w, logger, "screenshot", service.ErrInvalidToken)
			return
		}
		select {
		case budget <- struct{}{}:
			defer func() { <-budget }()
		case <-r.Context().Done():
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, service.MaxScreenshotBytes+(64<<10))
		reader, err := r.MultipartReader()
		if err != nil {
			writeError(w, 415, "Content-Type must be multipart/form-data")
			return
		}
		form, refused := readUploadForm(reader)
		if refused != nil {
			refused.write(w)
			return
		}
		result, err := images.Upload(r.Context(), principal.Session.Token, form.eventID, form.index, form.clientAt, bytes.NewReader(form.image))
		if err != nil {
			serviceError(w, logger, "upload screenshot", err)
			return
		}
		writeJSON(w, 200, result)
	}
}

// uploadForm is what a screenshot upload says: the focus loss's event the picture is of, which capture of it this is, when the
// application says it took it (a diagnostic only: the server's receipt time is the one trusted), and the picture.
type uploadForm struct {
	eventID  int64
	index    int
	clientAt *time.Time
	image    []byte
}

// formRefusal is why an upload's form is refused: a status and a message, or a body that could not be read.
type formRefusal struct {
	status  int
	message string
	err     error
}

func refuseForm(status int, message string) *formRefusal {
	return &formRefusal{status: status, message: message}
}

func (f *formRefusal) write(w http.ResponseWriter) {
	if f.err != nil {
		bodyError(w, f.err)
		return
	}
	writeError(w, f.status, f.message)
}

// readUploadForm reads the form of an upload: at most four fields, each once; the event and the picture are required.
func readUploadForm(reader *multipart.Reader) (uploadForm, *formRefusal) {
	var form uploadForm
	seen := map[string]bool{}
	for count := 0; ; count++ {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil || count >= 4 {
			return form, refuseForm(400, "invalid multipart screenshot")
		}
		name := part.FormName()
		if seen[name] {
			return form, refuseForm(400, "duplicate multipart field")
		}
		seen[name] = true
		value, refused := readFormField(part, name)
		if refused == nil {
			refused = form.set(name, value, part.Header.Get("Content-Type"))
		}
		if refused != nil {
			return form, refused
		}
	}
	if form.eventID <= 0 || len(form.image) == 0 {
		return form, refuseForm(400, "event_log_id and image are required")
	}
	return form, nil
}

// readFormField reads one field up to its limit: the picture's, or 128 bytes for the others.
func readFormField(part *multipart.Part, name string) ([]byte, *formRefusal) {
	limit := int64(128)
	if name == "image" {
		limit = service.MaxScreenshotBytes
	}
	value, err := io.ReadAll(io.LimitReader(part, limit+1))
	if err != nil {
		return nil, &formRefusal{err: err}
	}
	if int64(len(value)) > limit {
		return nil, refuseForm(413, "screenshot field too large")
	}
	return value, nil
}

// set takes one field of the form; contentType is the field's own, which only the picture has.
func (form *uploadForm) set(name string, value []byte, contentType string) *formRefusal {
	switch name {
	case "event_log_id":
		id, err := strconv.ParseInt(string(value), 10, 64)
		if err != nil || id <= 0 {
			return refuseForm(400, "invalid event reference")
		}
		form.eventID = id
	case "capture_index":
		// Which capture of the focus loss this is: 0 at the threshold, then one per capture interval.
		index, err := strconv.Atoi(string(value))
		if err != nil || index < 0 {
			return refuseForm(400, "invalid capture index")
		}
		form.index = index
	case "client_captured_at":
		at, err := time.Parse(time.RFC3339Nano, string(value))
		if err != nil {
			return refuseForm(400, "invalid diagnostic capture time")
		}
		at = at.UTC()
		form.clientAt = &at
	case "image":
		if contentType != "image/png" && contentType != "image/jpeg" {
			return refuseForm(415, "image must be PNG or JPEG")
		}
		form.image = value
	default:
		return refuseForm(400, "unexpected multipart field")
	}
	return nil
}

func screenshotGetHandler(images ScreenshotAPI, logger *slog.Logger, thumbnail bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			writeError(w, 400, "invalid screenshot ID")
			return
		}
		data, contentType, err := images.Get(r.Context(), id, thumbnail)
		if err != nil {
			serviceError(w, logger, "read screenshot", err)
			return
		}
		extension := ".png"
		if contentType == "image/jpeg" {
			extension = ".jpg"
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="screenshot-%d%s"`, id, extension))
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(200)
		_, _ = w.Write(data)
	}
}
func screenshotPurgeHandler(images ScreenshotAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		input, ok := decodeBody[struct {
			Confirm bool `json:"confirm"`
		}](w, r, 1024)
		if !ok {
			return
		}
		if !input.Confirm {
			writeError(w, 400, "explicit purge confirmation required")
			return
		}
		result, err := images.Purge(r.Context(), r.PathValue("id"))
		if err != nil {
			serviceError(w, logger, "purge screenshots", err)
			return
		}
		writeJSON(w, 200, result)
	}
}
