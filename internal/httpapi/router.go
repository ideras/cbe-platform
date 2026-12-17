package httpapi

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"exam-platform/internal/clock"
)

func New(clock clock.Clock, sessions SessionAPI, logger *slog.Logger, options ...Options) http.Handler {
	cfg := routerOptions(options)
	mux := http.NewServeMux()
	studentRoutes(mux, clock, sessions, logger, cfg)
	admin := http.NewServeMux()
	if cfg.Workspace != nil {
		workspaceRoutes(mux, admin, sessions, logger, cfg.Workspace)
	}
	if cfg.Screenshots != nil {
		mux.Handle("POST /screenshot", StudentAuth(sessions, logger, screenshotUploadHandler(cfg.Screenshots, logger)))
		admin.Handle("GET /admin/screenshot/{id}", screenshotGetHandler(cfg.Screenshots, logger, false))
		admin.Handle("GET /admin/screenshot/{id}/thumbnail", screenshotGetHandler(cfg.Screenshots, logger, true))
		admin.Handle("POST /admin/purge-screenshots/{id}", screenshotPurgeHandler(cfg.Screenshots, logger))
	}
	if cfg.Exams != nil {
		examRoutes(admin, logger, cfg)
	}
	if cfg.Publisher != nil {
		admin.Handle("GET /admin/exams", catalogHandler(cfg.Publisher, cfg.Version, cfg.Workspace, logger))
		admin.Handle("POST /admin/exam/{id}/publish", publishHandler(cfg.Publisher, logger))
		admin.Handle("POST /admin/unpublish", unpublishHandler(cfg.Publisher, logger))
	}
	if cfg.Classes != nil {
		classRoutes(admin, logger, cfg)
	}
	if cfg.Proctor != nil {
		proctorRoutes(admin, logger, cfg.Proctor)
	}
	guardedAdmin := AdminAuth(cfg.AdminToken, admin)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Authorize before ServeMux's method checks and path-normalization redirects.
		if r.URL.Path == "/admin" || strings.HasPrefix(r.URL.Path, "/admin/") {
			guardedAdmin.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// routerOptions are the options New was given, or the defaults, with the body limits that were left out set.
func routerOptions(options []Options) Options {
	cfg := Options{MaxJSONBytes: 1 << 20, MaxRosterBytes: DefaultMaxRosterBytes}
	if len(options) > 0 {
		cfg = options[0]
		if cfg.MaxJSONBytes <= 0 {
			cfg.MaxJSONBytes = 1 << 20
		}
		if cfg.MaxRosterBytes <= 0 {
			cfg.MaxRosterBytes = DefaultMaxRosterBytes
		}
	}
	return cfg
}

// studentRoutes are the routes of the student application, and the health check.
func studentRoutes(mux *http.ServeMux, clock clock.Clock, sessions SessionAPI, logger *slog.Logger, cfg Options) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, struct {
			Status     string `json:"status"`
			ServerTime string `json:"server_time"`
		}{Status: "ok", ServerTime: clock.Now().UTC().Format(time.RFC3339Nano)})
	})
	if cfg.Rules != nil {
		mux.HandleFunc("GET /rules", rulesHandler(cfg.Rules, logger))
	}
	mux.Handle("POST /login", loginHandler(sessions, logger, cfg.Workspace, newLoginThrottle(clock)))
	mux.Handle("GET /session-status", StudentAuth(sessions, logger, http.HandlerFunc(statusHandler)))
	mux.Handle("GET /exam", StudentAuth(sessions, logger, examHandler(sessions, logger)))
	mux.Handle("POST /autosave", StudentAuth(sessions, logger, answerHandler(sessions, logger, cfg.MaxJSONBytes, false)))
	mux.Handle("POST /submit", StudentAuth(sessions, logger, answerHandler(sessions, logger, cfg.MaxJSONBytes, true)))
	mux.Handle("POST /advance", StudentAuth(sessions, logger, advanceHandler(sessions, logger, cfg.MaxJSONBytes)))
	mux.Handle("POST /heartbeat", StudentAuth(sessions, logger, heartbeatHandler(sessions, logger)))
	mux.Handle("POST /event", StudentAuth(sessions, logger, eventHandler(sessions, logger)))
}

// workspaceRoutes are the routes of workspace exams: the student's workspace and its socket, and the proctor's import,
// snapshots, submissions, reports, gradings and image builds.
func workspaceRoutes(mux, admin *http.ServeMux, sessions SessionAPI, logger *slog.Logger, workspace WorkspaceAPI) {
	mux.Handle("GET /workspace", StudentAuth(sessions, logger, workspaceViewHandler(workspace, logger)))
	mux.Handle("GET /workspace/ws", StudentAuth(sessions, logger, workspaceSocketHandler(workspace, logger)))
	admin.Handle("POST /admin/class/{id}/workspace-exam", importWorkspaceHandler(workspace, logger))
	admin.Handle("GET /admin/workspace/room", workspaceRoomHandler(workspace, logger))
	admin.Handle("POST /admin/workspace/room/remove", workspaceRemoveHandler(workspace, logger))
	admin.Handle("GET /admin/workspace/session/{id}", workspaceAdminHandler(workspace, logger))
	admin.Handle("GET /admin/workspace/snapshot/{id}/tar", workspaceSnapshotHandler(workspace, logger))
	admin.Handle("GET /admin/workspace/exam/{id}/roster", workspaceRosterHandler(workspace, logger))
	admin.Handle("GET /admin/workspace/exam/{id}/erase", workspaceErasePreviewHandler(workspace, logger))
	admin.Handle("POST /admin/workspace/exam/{id}/erase", workspaceEraseHandler(workspace, logger))
	admin.Handle("GET /admin/workspace/exam/{id}/grades.csv", workspaceGradesHandler(workspace, logger))
	admin.Handle("GET /admin/workspace/snapshot/{id}/tree", workspaceTreeHandler(workspace, logger, false))
	admin.Handle("GET /admin/workspace/snapshot/{id}/file", workspaceFileHandler(workspace, logger, false))
	admin.Handle("GET /admin/workspace/snapshot/{id}/bytes", workspaceBytesHandler(workspace, logger, false))
	admin.Handle("GET /admin/workspace/submission/{id}/tree", workspaceTreeHandler(workspace, logger, true))
	admin.Handle("GET /admin/workspace/submission/{id}/file", workspaceFileHandler(workspace, logger, true))
	admin.Handle("GET /admin/workspace/submission/{id}/bytes", workspaceBytesHandler(workspace, logger, true))
	admin.Handle("GET /admin/workspace/submission/{id}/zip", workspaceZipHandler(workspace, logger))
	admin.Handle("GET /admin/workspace/session/{id}/report", workspaceReportHandler(workspace, logger))
	admin.Handle("GET /admin/workspace/terminal/{id}/cast", workspaceCastHandler(workspace, logger))
	admin.Handle("POST /admin/workspace/exam/{id}/grade", workspaceGradeExamHandler(workspace, logger))
	admin.Handle("POST /admin/workspace/exam/{id}/grader/check", workspaceGraderCheckHandler(workspace, logger))
	admin.Handle("PUT /admin/workspace/exam/{id}/grader", workspaceGraderHandler(workspace, logger))
	admin.Handle("POST /admin/workspace/session/{id}/grade", workspaceGradeSessionHandler(workspace, logger))
	admin.Handle("GET /admin/workspace/session/{id}/gradings", workspaceGradingsHandler(workspace, logger))
	admin.Handle("GET /admin/workspace/grading/{id}", workspaceGradingHandler(workspace, logger))
	admin.Handle("POST /admin/workspace/grading/{id}/confirm", workspaceConfirmHandler(workspace, logger, false))
	admin.Handle("POST /admin/workspace/grading/{id}/unconfirm", workspaceConfirmHandler(workspace, logger, true))
	admin.Handle("POST /admin/workspace/exam/{id}/image/build", workspaceImageBuildHandler(workspace, logger))
	admin.Handle("GET /admin/workspace/exam/{id}/image", workspaceImageHandler(workspace, logger))
	admin.Handle("GET /admin/workspace/exam/{id}/image/build/{build}", workspaceImageBuildLogHandler(workspace, logger))
}

// examRoutes are the proctor's routes of one exam: import, read, PIN and delete.
func examRoutes(admin *http.ServeMux, logger *slog.Logger, cfg Options) {
	admin.Handle("POST /admin/class/{id}/exam", createExamHandler(cfg.Exams, logger, cfg.MaxJSONBytes))
	admin.Handle("GET /admin/exam/{id}", examDetailHandler(cfg.Exams, logger))
	admin.Handle("GET /admin/exam/{id}/pin", examPINHandler(cfg.Exams, logger))
	admin.Handle("DELETE /admin/exam/{id}", deleteExamHandler(cfg.Exams, logger))
}

// classRoutes are the proctor's routes of classes and their rosters.
func classRoutes(admin *http.ServeMux, logger *slog.Logger, cfg Options) {
	admin.Handle("GET /admin/classes", classListHandler(cfg.Classes, logger))
	admin.Handle("POST /admin/classes", classCreateHandler(cfg.Classes, logger, cfg.MaxRosterBytes))
	admin.Handle("GET /admin/class/{id}/students", classStudentsHandler(cfg.Classes, logger))
	admin.Handle("PATCH /admin/class/{id}", classRenameHandler(cfg.Classes, logger))
	admin.Handle("DELETE /admin/class/{id}", classDeleteHandler(cfg.Classes, logger))
	admin.Handle("PUT /admin/class/{id}/roster", classRosterHandler(cfg.Classes, logger, cfg.MaxRosterBytes))
}

// proctorRoutes are the proctor's routes of the sessions of an exam, its timing and the settings. Releasing a login and
// changing the timing exist only when the proctor service can do them.
func proctorRoutes(admin *http.ServeMux, logger *slog.Logger, proctor ProctorAPI) {
	admin.Handle("GET /admin/sessions", proctorListHandler(proctor, logger))
	admin.Handle("GET /admin/session/{id}/timeline", proctorTimelineHandler(proctor, logger))
	admin.Handle("GET /admin/session/{id}/submission", proctorSubmissionHandler(proctor, logger))
	admin.Handle("POST /admin/force-submit/{id}", forceSubmitHandler(proctor, logger))
	admin.Handle("POST /admin/session/{id}/unlock", unlockHandler(proctor, logger))
	if gate, ok := proctor.(LoginGateAPI); ok {
		admin.Handle("POST /admin/session/{id}/release-login", releaseLoginHandler(gate, logger))
	}
	if timing, ok := proctor.(TimingAPI); ok {
		admin.Handle("PUT /admin/exam/{id}/end-time", endTimeHandler(timing, logger))
		admin.Handle("POST /admin/session/{id}/extend-grace", extendGraceHandler(timing, logger, false))
		admin.Handle("POST /admin/exam/{id}/extend-grace", extendGraceHandler(timing, logger, true))
	}
	admin.Handle("GET /admin/settings", settingsHandler(proctor, logger))
	admin.Handle("PUT /admin/settings", saveSettingsHandler(proctor, logger))
}
