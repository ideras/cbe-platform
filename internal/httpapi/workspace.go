package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"strconv"
	"time"

	"exam-platform/internal/domain"
	"exam-platform/internal/runner"
	"exam-platform/internal/workspace"
)

// WorkspaceAPI is what the routes of workspace exams need; internal/workspace's Service is it.
type WorkspaceAPI interface {
	OnLogin(session string)
	Serve(w http.ResponseWriter, r *http.Request, session string)
	Import(ctx context.Context, classID string, document, starter, grading, image []byte) (string, error)
	Student(ctx context.Context, session string) (workspace.StudentView, error)
	Admin(ctx context.Context, session string) (workspace.AdminSession, error)
	SnapshotTar(ctx context.Context, id int64, w io.Writer) error
	Roster(ctx context.Context, examID string) ([]workspace.RosterEntry, error)
	Room(ctx context.Context, examID string) (workspace.Room, error)
	ErasePreview(ctx context.Context, examID string) (workspace.ErasePreview, error)
	EraseWork(ctx context.Context, examID string, students int) (workspace.Erased, error)
	RemoveUnused(ctx context.Context, session string) (workspace.Removal, error)
	SnapshotTree(ctx context.Context, id int64) ([]workspace.TreeEntry, error)
	SnapshotFile(ctx context.Context, id int64, path string) (workspace.FileContent, error)
	SubmissionTree(ctx context.Context, id int64) ([]workspace.TreeEntry, error)
	SubmissionFile(ctx context.Context, id int64, path string) (workspace.FileContent, error)
	SnapshotBytes(ctx context.Context, id int64, path string) ([]byte, error)
	SubmissionBytes(ctx context.Context, id int64, path string) ([]byte, error)
	SubmissionZip(ctx context.Context, id int64, w io.Writer) error
	Report(ctx context.Context, session string) (string, error)
	GradesCSV(ctx context.Context, examID string) ([]byte, error)
	OpenCast(ctx context.Context, id int64) (*os.File, workspace.TerminalRecord, error)
	// Grading (Phase 6): a proctor starts gradings, reads their results and confirms a grade.
	GradeExam(ctx context.Context, examID string, sessions []string) (workspace.Started, error)
	GradeSession(ctx context.Context, session string, submission int64) (int64, error)
	Gradings(ctx context.Context, session string) (workspace.AdminGradings, error)
	Grading(ctx context.Context, id int64) (workspace.AdminGrading, error)
	ConfirmGrading(ctx context.Context, id int64) error
	UnconfirmGrading(ctx context.Context, id int64) error
	CheckGrader(ctx context.Context, examID string, document []byte) (workspace.GraderCheck, error)
	ReplaceGrader(ctx context.Context, examID string, document, grading []byte) (workspace.GraderUse, error)
	// Images (Phase 7): a proctor builds an exam's own image before publishing, and reads the build and its log.
	StartImageBuild(ctx context.Context, examID string, rebuild bool) (workspace.ImageView, error)
	ImageView(ctx context.Context, examID string, withLog bool, logFrom int64) (workspace.ImageView, error)
	ImageBuildLog(ctx context.Context, examID string, id int64) (workspace.ImageBuildView, error)
	ImageStates(ctx context.Context) (map[string]workspace.ExamImage, error)
}

// maxImportBytes is the most a package import may be: the document and the three bundles.
const maxImportBytes = workspace.MaxDocumentBytes + 3*workspace.MaxBundleBytes + 1<<20

func workspaceError(w http.ResponseWriter, logger *slog.Logger, operation string, err error) {
	var invalid *workspace.ValidationError
	switch {
	case errors.As(err, &invalid):
		writeJSON(w, http.StatusBadRequest, problemResponse{Error: "invalid workspace exam", Problems: invalid.Problems})
	case errors.Is(err, workspace.ErrNotFound), errors.Is(err, domain.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, workspace.ErrNoGrading):
		writeError(w, http.StatusConflict, "this exam has no grading folder, so there is nothing to grade it with")
	case errors.Is(err, workspace.ErrNoImage):
		writeError(w, http.StatusConflict, "this exam has no image folder: it runs in its course image, so there is nothing to build")
	case errors.Is(err, workspace.ErrBuildBusy):
		writeError(w, http.StatusConflict, "this exam's image is already waiting to be built or being built")
	case errors.Is(err, workspace.ErrImageNotBuilt):
		writeError(w, http.StatusConflict, "this exam's own image has not been built")
	case errors.Is(err, workspace.ErrNoSubmission):
		writeError(w, http.StatusConflict, "this student has not submitted anything")
	case errors.Is(err, workspace.ErrBusy):
		writeError(w, http.StatusConflict, "this student is already waiting to be graded or being graded")
	case errors.Is(err, workspace.ErrGraderBusy):
		writeError(w, http.StatusConflict, "a grading of this exam is waiting or running, so its grader cannot be replaced now; nothing was changed")
	case errors.Is(err, workspace.ErrSameGrader):
		writeError(w, http.StatusConflict, "the exam already has this grader; nothing was changed")
	case errors.Is(err, workspace.ErrNotGraded):
		writeError(w, http.StatusConflict, "only a run that is done can be confirmed")
	case errors.Is(err, workspace.ErrErased):
		writeError(w, http.StatusGone, "the student work of this exam was erased")
	case errors.Is(err, workspace.ErrEraseBlocked):
		writeError(w, http.StatusConflict, "the exam's student work cannot be erased yet; nothing was changed")
	case errors.Is(err, workspace.ErrEraseChanged):
		writeError(w, http.StatusConflict, "the students with work are not the ones you confirmed; nothing was changed")
	case errors.Is(err, workspace.ErrNothingToErase):
		writeError(w, http.StatusConflict, "there is no student work to erase")
	case errors.Is(err, workspace.ErrOver):
		writeError(w, http.StatusGone, "the exam is over")
	case errors.Is(err, workspace.ErrLocked):
		writeError(w, http.StatusLocked, "the exam is locked")
	default:
		logger.Error("workspace", "operation", operation, "error", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
	}
}

// packageParts reads the parts of a workspace package out of multipart form data: each name in limits, with the most bytes it may have. What
// it cannot read it answers, and returns nil.
func packageParts(w http.ResponseWriter, r *http.Request, limits map[string]int64, names string) map[string][]byte {
	// A package can be 40 MiB, which the server's usual limits of seconds for a request are too short for on a slow link.
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(5 * time.Minute))
	_ = controller.SetWriteDeadline(time.Now().Add(5 * time.Minute))
	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be multipart/form-data")
		return nil
	}
	reader := multipart.NewReader(http.MaxBytesReader(w, r.Body, maxImportBytes), params["boundary"])
	parts := map[string][]byte{}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return parts
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "the form could not be read")
			return nil
		}
		limit, known := limits[part.FormName()]
		if !known {
			writeError(w, http.StatusBadRequest, "unknown part "+strconv.Quote(part.FormName())+"; the parts are "+names)
			return nil
		}
		if _, again := parts[part.FormName()]; again {
			writeError(w, http.StatusBadRequest, "the part "+part.FormName()+" is there twice")
			return nil
		}
		data, err := io.ReadAll(io.LimitReader(part, limit+1))
		if err != nil || int64(len(data)) > limit {
			writeError(w, http.StatusRequestEntityTooLarge, "the part "+part.FormName()+" is too large")
			return nil
		}
		parts[part.FormName()] = data
	}
}

// importWorkspaceHandler takes a workspace package: multipart form data with the compiled document (document), the starter bundle
// (starter) and, when the package has them, the grading bundle (grading) and the build context of the exam's own image (image).
func importWorkspaceHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	limits := map[string]int64{"document": workspace.MaxDocumentBytes, "starter": workspace.MaxBundleBytes, "grading": workspace.MaxBundleBytes, "image": workspace.MaxBundleBytes}
	return func(w http.ResponseWriter, r *http.Request) {
		parts := packageParts(w, r, limits, "document, starter, grading and image")
		if parts == nil {
			return
		}
		id, err := api.Import(r.Context(), r.PathValue("id"), parts["document"], parts["starter"], parts["grading"], parts["image"])
		if err != nil {
			workspaceError(w, logger, "import", err)
			return
		}
		writeJSON(w, http.StatusCreated, struct {
			ID string `json:"exam_id"`
		}{id})
	}
}

// workspaceGraderCheckHandler says what replacing the exam's grader with a package's would meet. The body is the package's compiled document.
func workspaceGraderCheckHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		document, err := io.ReadAll(http.MaxBytesReader(w, r.Body, workspace.MaxDocumentBytes))
		if err != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "the document is too large")
			return
		}
		check, err := api.CheckGrader(r.Context(), r.PathValue("id"), document)
		workspaceAnswer(w, logger, "check a grader", check, err)
	}
}

// workspaceGraderHandler replaces the exam's grader: multipart form data with a package's compiled document (document) and its grading bundle
// (grading).
func workspaceGraderHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	limits := map[string]int64{"document": workspace.MaxDocumentBytes, "grading": workspace.MaxBundleBytes}
	return func(w http.ResponseWriter, r *http.Request) {
		parts := packageParts(w, r, limits, "document and grading")
		if parts == nil {
			return
		}
		use, err := api.ReplaceGrader(r.Context(), r.PathValue("id"), parts["document"], parts["grading"])
		workspaceAnswer(w, logger, "replace a grader", use, err)
	}
}

func workspaceViewHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := PrincipalFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		view, err := api.Student(r.Context(), principal.Session.ID)
		if err != nil {
			workspaceError(w, logger, "view", err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	}
}

func workspaceSocketHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := PrincipalFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		api.Serve(w, r, principal.Session.ID)
	}
}

func workspaceAdminHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		view, err := api.Admin(r.Context(), r.PathValue("id"))
		if err != nil {
			workspaceError(w, logger, "admin", err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	}
}

func workspaceSnapshotHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusBadRequest, "invalid snapshot")
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
		w.Header().Set("Content-Type", "application/x-tar")
		w.Header().Set("Cache-Control", "no-store")
		if err := api.SnapshotTar(r.Context(), id, w); err != nil {
			// Both are known before anything is written.
			if errors.Is(err, workspace.ErrNotFound) || errors.Is(err, workspace.ErrErased) {
				w.Header().Del("Content-Type")
				workspaceError(w, logger, "download", err)
				return
			}
			logger.Error("workspace snapshot download", "error", err)
		}
	}
}

func idOf(w http.ResponseWriter, r *http.Request, what string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid "+what)
		return 0, false
	}
	return id, true
}

// workspaceRosterHandler lists the workspaces of an exam's students (404 when the exam is not a workspace exam).
func workspaceRosterHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		roster, err := api.Roster(r.Context(), r.PathValue("id"))
		if err != nil {
			workspaceError(w, logger, "roster", err)
			return
		}
		writeJSON(w, http.StatusOK, struct {
			Students []workspace.RosterEntry `json:"students"`
		}{roster})
	}
}

// workspaceRoomHandler says how much room there is for workspaces, for ?exam= or the published exam (404 when the exam asked for is
// not a workspace exam).
func workspaceRoomHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		query, ok := proctorQuery(w, r, "exam")
		if !ok {
			return
		}
		room, err := api.Room(r.Context(), query.Get("exam"))
		workspaceAnswer(w, logger, "room", room, err)
	}
}

// workspaceRemoveHandler removes one failed or left over container: {"session": ID}. The answer says whether it was removed or kept.
func workspaceRemoveHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		input, ok := decodeBody[struct {
			Session string `json:"session"`
		}](w, r, 1<<10)
		if !ok {
			return
		}
		if !runner.ValidID(input.Session) {
			writeError(w, http.StatusBadRequest, "session must be an ID")
			return
		}
		removal, err := api.RemoveUnused(r.Context(), input.Session)
		workspaceAnswer(w, logger, "remove an unused container", removal, err)
	}
}

// workspaceErasePreviewHandler says what erasing the exam's student work would do, and what stands in the way.
func workspaceErasePreviewHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		preview, err := api.ErasePreview(r.Context(), r.PathValue("id"))
		workspaceAnswer(w, logger, "preview the erasure of student work", preview, err)
	}
}

// workspaceEraseHandler erases the exam's student work: {"students": N}, the number the proctor confirmed.
func workspaceEraseHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		input, ok := decodeBody[struct {
			Students int `json:"students"`
		}](w, r, 1<<10)
		if !ok {
			return
		}
		erased, err := api.EraseWork(r.Context(), r.PathValue("id"), input.Students)
		workspaceAnswer(w, logger, "erase student work", erased, err)
	}
}

// workspaceAnswer writes what was asked of the workspaces, or why it could not be had.
func workspaceAnswer(w http.ResponseWriter, logger *slog.Logger, what string, value any, err error) {
	if err != nil {
		workspaceError(w, logger, what, err)
		return
	}
	writeJSON(w, http.StatusOK, value)
}

// workspaceTreeHandler lists the files of a snapshot or a submission.
func workspaceTreeHandler(api WorkspaceAPI, logger *slog.Logger, submission bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := idOf(w, r, "id")
		if !ok {
			return
		}
		var entries []workspace.TreeEntry
		var err error
		if submission {
			entries, err = api.SubmissionTree(r.Context(), id)
		} else {
			entries, err = api.SnapshotTree(r.Context(), id)
		}
		if err != nil {
			workspaceError(w, logger, "tree", err)
			return
		}
		writeJSON(w, http.StatusOK, struct {
			Entries []workspace.TreeEntry `json:"entries"`
		}{entries})
	}
}

// workspaceFileHandler reads one file of a snapshot or a submission, as text for the viewer.
func workspaceFileHandler(api WorkspaceAPI, logger *slog.Logger, submission bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := idOf(w, r, "id")
		if !ok {
			return
		}
		query, ok := proctorQuery(w, r, "path")
		if !ok {
			return
		}
		var file workspace.FileContent
		var err error
		if submission {
			file, err = api.SubmissionFile(r.Context(), id, query.Get("path"))
		} else {
			file, err = api.SnapshotFile(r.Context(), id, query.Get("path"))
		}
		if err != nil {
			workspaceError(w, logger, "file", err)
			return
		}
		writeJSON(w, http.StatusOK, file)
	}
}

// workspaceBytesHandler reads one file of a snapshot or a submission as it is, for the review to show as a picture: a regular file of
// at most workspace.MaxViewedPicture (413 when it is larger). The bytes are the student's: they are sent as data, never to be sniffed
// or shown by whatever reads them.
func workspaceBytesHandler(api WorkspaceAPI, logger *slog.Logger, submission bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := idOf(w, r, "id")
		if !ok {
			return
		}
		query, ok := proctorQuery(w, r, "path")
		if !ok {
			return
		}
		var data []byte
		var err error
		if submission {
			data, err = api.SubmissionBytes(r.Context(), id, query.Get("path"))
		} else {
			data, err = api.SnapshotBytes(r.Context(), id, query.Get("path"))
		}
		if errors.Is(err, workspace.ErrTooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "the file is larger than the review shows")
			return
		}
		if err != nil {
			workspaceError(w, logger, "bytes", err)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Disposition", "attachment")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}
}

// workspaceZipHandler downloads a submission's files as a zip.
func workspaceZipHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := idOf(w, r, "submission")
		if !ok {
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Cache-Control", "no-store")
		if err := api.SubmissionZip(r.Context(), id, w); err != nil {
			// Both are known before anything is written.
			if errors.Is(err, workspace.ErrNotFound) || errors.Is(err, workspace.ErrErased) {
				w.Header().Del("Content-Type")
				workspaceError(w, logger, "download", err)
				return
			}
			logger.Error("workspace submission download", "error", err)
		}
	}
}

// workspaceReportHandler downloads the Markdown report of a student's latest submission.
func workspaceReportHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		report, err := api.Report(r.Context(), r.PathValue("id"))
		if err != nil {
			workspaceError(w, logger, "report", err)
			return
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, report)
	}
}

// workspaceGradesHandler downloads the exam's grade sheet, a CSV (Phase 8).
func workspaceGradesHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sheet, err := api.GradesCSV(r.Context(), r.PathValue("id"))
		if err != nil {
			workspaceError(w, logger, "grades", err)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="grades.csv"`)
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(sheet)
	}
}

// workspaceCastHandler downloads a terminal's transcript, an asciinema v2 file.
func workspaceCastHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := idOf(w, r, "terminal")
		if !ok {
			return
		}
		file, _, err := api.OpenCast(r.Context(), id)
		if err != nil {
			workspaceError(w, logger, "transcript", err)
			return
		}
		defer file.Close()
		w.Header().Set("Content-Type", "application/x-asciicast")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.Copy(w, file)
	}
}

// gradeBody is what the two grading requests may carry: for the exam, the students to grade (none means all of them); for a student, the
// submission (none means the latest).
type gradeBody struct {
	Sessions   []string `json:"sessions"`
	Submission int64    `json:"submission"`
}

func readGradeBody(w http.ResponseWriter, r *http.Request) (gradeBody, bool) {
	var body gradeBody
	if r.ContentLength == 0 {
		return body, true
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "the body is JSON with sessions or submission")
		return body, false
	}
	return body, true
}

// workspaceGradeExamHandler queues the latest submission of the exam's students, or of the students named.
func workspaceGradeExamHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, ok := readGradeBody(w, r)
		if !ok {
			return
		}
		started, err := api.GradeExam(r.Context(), r.PathValue("id"), body.Sessions)
		if err != nil {
			workspaceError(w, logger, "grade exam", err)
			return
		}
		writeJSON(w, http.StatusAccepted, started)
	}
}

// workspaceGradeSessionHandler queues one student's submission, the one named or the latest.
func workspaceGradeSessionHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, ok := readGradeBody(w, r)
		if !ok {
			return
		}
		id, err := api.GradeSession(r.Context(), r.PathValue("id"), body.Submission)
		if err != nil {
			workspaceError(w, logger, "grade session", err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]int64{"grading": id})
	}
}

func workspaceGradingsHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		view, err := api.Gradings(r.Context(), r.PathValue("id"))
		if err != nil {
			workspaceError(w, logger, "gradings", err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	}
}

func workspaceGradingHandler(api WorkspaceAPI, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := idOf(w, r, "grading")
		if !ok {
			return
		}
		view, err := api.Grading(r.Context(), id)
		if err != nil {
			workspaceError(w, logger, "grading", err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	}
}

// workspaceConfirmHandler confirms a finished grading as the student's grade, or (undo) takes the confirmation back.
func workspaceConfirmHandler(api WorkspaceAPI, logger *slog.Logger, undo bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := idOf(w, r, "grading")
		if !ok {
			return
		}
		var err error
		if undo {
			err = api.UnconfirmGrading(r.Context(), id)
		} else {
			err = api.ConfirmGrading(r.Context(), id)
		}
		if err != nil {
			workspaceError(w, logger, "confirm grading", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"confirmed": !undo})
	}
}
