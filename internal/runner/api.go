package runner

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"strings"
	"time"
)

// The most a request body may be.
const (
	maxJSONBody = 4 << 10
	maxSeedBody = MaxSeedBytes + MaxSeedFiles*1024 + 1<<20
	// maxGradeBody is a grading request: the submission, the bundle and the framing.
	maxGradeBody = MaxSubmissionBytes + MaxSeedFiles*1024 + maxSeedBody + 1<<20
	// maxBuildBody is an image build's request: the build context and the framing.
	maxBuildBody = maxBuildContextBytes + maxBuildContextFiles*1024 + 1<<20
)

// UpgradeProtocol is what agent.connect upgrades the connection to: from then on it is the agent's own socket.
const UpgradeProtocol = "cbe-agent/1"

// Handler is the runner's API (Appendix E, as built in Phase 3, with container.seed added: decision P3-4):
//
//	GET  /v1/ping
//	POST /v1/containers                            container.create   {"session","exam","image","resources"}
//	PUT  /v1/containers/{session}/seed             container.seed     the starter bundle, a tar
//	POST /v1/containers/{session}/{start|pause|unpause|stop|remove}
//	GET  /v1/containers/{session}                  container.status
//	GET  /v1/containers/{session}/stats            container.stats
//	GET  /v1/exams/{exam}/stats                    container.stats of an exam
//	GET  /v1/containers/{session}/archive?path=    container.archive  a tar stream of /work/. or a path under /work
//	GET  /v1/containers/{session}/agent            agent.connect      upgrades to a raw connection to the agent
//	GET  /v1/containers                            container.list     every container and note the runner has, and the memory budget they are counted against
//	GET  /v1/images?name=                          image.inspect
//	POST /v1/images/remove                         image.remove       an exam's built image, by name (cbe-exam/EXAM:BUILD); nothing else
//	POST /v1/grading                               grading.run        multipart: request (JSON), submission (a tar), grading (a tar); answers the run's result
//	POST /v1/images/build                          image.build        multipart: request (JSON), context (a tar); answers with a stream (below)
//
// Every request carries the shared secret as a bearer token. Anything else is 404 or 405; bodies are strict JSON, and a field that
// is not in the request is refused, so there is no way to ask for a mount, a capability or a network.
func Handler(svc *Service, secret string, logger *slog.Logger) http.Handler {
	a := &runnerAPI{svc: svc, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"runner": "cbe-runner"})
	})
	mux.HandleFunc("POST /v1/containers", a.create)
	mux.HandleFunc("PUT /v1/containers/{session}/seed", a.seed)
	for action, do := range map[string]func(context.Context, string) (Status, error){"start": svc.Start, "pause": svc.Pause, "unpause": svc.Unpause, "stop": svc.Stop, "retire": svc.Retire} {
		mux.HandleFunc("POST /v1/containers/{session}/"+action, a.change("container."+action, do))
	}
	mux.HandleFunc("POST /v1/containers/{session}/remove", a.remove)
	mux.HandleFunc("GET /v1/containers", a.list)
	mux.HandleFunc("GET /v1/containers/{session}", a.status)
	mux.HandleFunc("GET /v1/containers/{session}/stats", a.stats)
	mux.HandleFunc("GET /v1/exams/{exam}/stats", a.examStats)
	mux.HandleFunc("GET /v1/containers/{session}/archive", a.archive)
	mux.HandleFunc("GET /v1/containers/{session}/agent", a.agent)
	mux.HandleFunc("GET /v1/images", a.imageInspect)
	mux.HandleFunc("POST /v1/images/remove", a.removeImage)
	mux.HandleFunc("POST /v1/grading", a.grade)
	mux.HandleFunc("POST /v1/images/build", a.buildImage)
	return authenticate(secret, mux, logger)
}

// runnerAPI is what the handlers of the runner's API share: the service they call and the log of the runner's own failures.
type runnerAPI struct {
	svc    *Service
	logger *slog.Logger
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// answer is the status and the words an error is answered with, and logs the ones that are the runner's own.
func (a *runnerAPI) answer(operation string, err error) (int, string) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, ErrBadRequest):
		status = http.StatusBadRequest
	case errors.Is(err, ErrNotApproved):
		status = http.StatusForbidden
	case errors.Is(err, ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, ErrConflict):
		status = http.StatusConflict
	case errors.Is(err, ErrFrozen):
		status = http.StatusLocked
	case errors.Is(err, ErrCapacity):
		status = http.StatusServiceUnavailable
	}
	message := err.Error()
	if status == http.StatusInternalServerError {
		a.logger.Error("runner operation failed", "operation", operation, "error", err)
		message = "the operation failed; see the runner's log"
	}
	return status, message
}

func (a *runnerAPI) fail(w http.ResponseWriter, operation string, err error) {
	status, message := a.answer(operation, err)
	writeJSON(w, status, map[string]string{"error": message})
}

// reply answers with the value and the status, or with the error when there is one.
func (a *runnerAPI) reply(w http.ResponseWriter, operation string, status int, value any, err error) {
	if err != nil {
		a.fail(w, operation, err)
		return
	}
	writeJSON(w, status, value)
}

// decodeStrict reads one JSON value into into, refusing a field into does not have and anything after the value.
func decodeStrict(r io.Reader, into any) bool {
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	return decoder.Decode(into) == nil && !decoder.More()
}

func (a *runnerAPI) create(w http.ResponseWriter, r *http.Request) {
	var req CreateRequest
	if !decodeStrict(http.MaxBytesReader(w, r.Body, maxJSONBody), &req) {
		a.fail(w, "container.create", badRequest("the request is not the JSON container.create takes (session, exam, image, resources)"))
		return
	}
	status, err := a.svc.Create(r.Context(), req)
	a.reply(w, "container.create", http.StatusCreated, status, err)
}

func (a *runnerAPI) seed(w http.ResponseWriter, r *http.Request) {
	status, err := a.svc.Seed(r.Context(), r.PathValue("session"), http.MaxBytesReader(w, r.Body, maxSeedBody))
	a.reply(w, "container.seed", http.StatusOK, status, err)
}

// change is the handler of an action on a session's container: start, pause, unpause, stop or retire.
func (a *runnerAPI) change(operation string, do func(context.Context, string) (Status, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		status, err := do(r.Context(), r.PathValue("session"))
		a.reply(w, operation, http.StatusOK, status, err)
	}
}

func (a *runnerAPI) remove(w http.ResponseWriter, r *http.Request) {
	err := a.svc.Remove(r.Context(), r.PathValue("session"))
	a.reply(w, "container.remove", http.StatusOK, map[string]bool{"removed": true}, err)
}

func (a *runnerAPI) list(w http.ResponseWriter, r *http.Request) {
	listing, err := a.svc.List(r.Context())
	a.reply(w, "container.list", http.StatusOK, listing, err)
}

func (a *runnerAPI) status(w http.ResponseWriter, r *http.Request) {
	status, err := a.svc.Status(r.Context(), r.PathValue("session"))
	a.reply(w, "container.status", http.StatusOK, status, err)
}

func (a *runnerAPI) stats(w http.ResponseWriter, r *http.Request) {
	stats, err := a.svc.Stats(r.Context(), r.PathValue("session"))
	a.reply(w, "container.stats", http.StatusOK, stats, err)
}

func (a *runnerAPI) examStats(w http.ResponseWriter, r *http.Request) {
	stats, err := a.svc.ExamStats(r.Context(), r.PathValue("exam"))
	if stats == nil {
		stats = []Stats{}
	}
	a.reply(w, "container.stats", http.StatusOK, map[string][]Stats{"containers": stats}, err)
}

func (a *runnerAPI) archive(w http.ResponseWriter, r *http.Request) {
	stream, err := a.svc.Archive(r.Context(), r.PathValue("session"), r.URL.Query().Get("path"))
	if err != nil {
		a.fail(w, "container.archive", err)
		return
	}
	defer stream.Close()
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, stream)
}

func (a *runnerAPI) agent(w http.ResponseWriter, r *http.Request) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), UpgradeProtocol) {
		a.fail(w, "agent.connect", badRequest("agent.connect upgrades the connection: send Upgrade: %s", UpgradeProtocol))
		return
	}
	agent, err := a.svc.ConnectAgent(r.Context(), r.PathValue("session"))
	if err != nil {
		a.fail(w, "agent.connect", err)
		return
	}
	relay(w, agent, a.logger)
}

func (a *runnerAPI) imageInspect(w http.ResponseWriter, r *http.Request) {
	status, err := a.svc.ImageInspect(r.Context(), r.URL.Query().Get("name"))
	a.reply(w, "image.inspect", http.StatusOK, status, err)
}

// openMultipart opens a multipart request whose first part, request, is the JSON of the operation (fields names what it holds),
// and reads that part into req. When the request is not that, it answers it and returns false.
func (a *runnerAPI) openMultipart(w http.ResponseWriter, r *http.Request, operation, parts, fields string, req any) (*multipart.Reader, bool) {
	reader, err := r.MultipartReader()
	if err != nil {
		a.fail(w, operation, badRequest("%s takes multipart/form-data with the parts %s", operation, parts))
		return nil, false
	}
	first, err := reader.NextPart()
	if err != nil || first.FormName() != "request" {
		a.fail(w, operation, badRequest("the first part of %s is request", operation))
		return nil, false
	}
	if !decodeStrict(io.LimitReader(first, maxJSONBody), req) {
		a.fail(w, operation, badRequest("the request is not the JSON %s takes (%s)", operation, fields))
		return nil, false
	}
	return reader, true
}

func (a *runnerAPI) grade(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxGradeBody)
	// The request comes first, so that it is checked before the two archives are read.
	var req GradeRequest
	reader, ok := a.openMultipart(w, r, "grading.run", "request, submission and grading", "grading, exam, image, timeout_seconds, resources", &req)
	if !ok {
		return
	}
	// The two archives are read in turn, each when the service asks for it, and in the order the plan names them.
	next := func(name string) *lazyPart {
		return &lazyPart{open: func() (io.Reader, error) {
			part, err := reader.NextPart()
			if err != nil || part.FormName() != name {
				return nil, badRequest("the next part of grading.run is %s", name)
			}
			return part, nil
		}}
	}
	result, err := a.svc.Grade(r.Context(), req, next("submission"), &drained{part: next("grading"), body: r.Body})
	a.reply(w, "grading.run", http.StatusOK, result, err)
}

func (a *runnerAPI) buildImage(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBuildBody)
	var req BuildRequest
	reader, ok := a.openMultipart(w, r, "image.build", "request and context", "exam, image, rebuild, timeout_seconds", &req)
	if !ok {
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "context" {
		a.fail(w, "image.build", badRequest("the second part of image.build is context"))
		return
	}
	// What the build prints goes to the client as it is printed (below), and the result is the last message.
	stream := newStreamWriter(w)
	defer stream.close()
	result, err := a.svc.BuildImageLive(r.Context(), req, &drained{part: part, body: r.Body}, stream)
	if err != nil {
		if stream.started() {
			// The answer has begun, with its status: the failure is the last message of the stream.
			status, message := a.answer("image.build", err)
			stream.fail(status, message)
			return
		}
		a.fail(w, "image.build", err)
		return
	}
	stream.finish(result)
}

// drained is a part of a request that, when it has been read to its end, reads the rest of the request's body to its end (the closing boundary, which is
// not wanted). Only a body that has been read to its end is watched by the server for a client that goes away, which is what cancels a build or a grading
// run: without it, one run in eight of a cancelled build went on to its end (found in CI, then reproduced: 11 of 80 runs of the test with -race).
type drained struct {
	part io.Reader
	body io.Reader
	done bool
}

func (d *drained) Read(p []byte) (int, error) {
	n, err := d.part.Read(p)
	if errors.Is(err, io.EOF) && !d.done {
		d.done = true
		_, _ = io.Copy(io.Discard, d.body)
	}
	return n, err
}

// lazyPart reads a part of a multipart request when it is first read, so that the parts are taken in order and none is read before it is
// wanted.
type lazyPart struct {
	open func() (io.Reader, error)
	r    io.Reader
	err  error
}

func (l *lazyPart) Read(p []byte) (int, error) {
	if l.r == nil && l.err == nil {
		l.r, l.err = l.open()
	}
	if l.err != nil {
		return 0, l.err
	}
	return l.r.Read(p)
}

// authenticate lets through only requests that carry the shared secret. The comparison takes the same time whatever the secret
// they send.
func authenticate(secret string, next http.Handler, logger *slog.Logger) http.Handler {
	expected := sha256.Sum256([]byte(secret))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, provided, found := strings.Cut(r.Header.Get("Authorization"), " ")
		actual := sha256.Sum256([]byte(provided))
		if secret == "" || len(r.Header.Values("Authorization")) != 1 || !found || !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare(expected[:], actual[:]) != 1 {
			logger.Warn("runner request refused: bad credential", "path", r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}` + "\n"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// relay takes over the connection and copies bytes between it and the agent, until either end closes. It does not read them: the
// exam server validates what the agent says, and the agent what the exam server says.
func relay(w http.ResponseWriter, agent net.Conn, logger *slog.Logger) {
	defer agent.Close()
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		logger.Error("agent.connect: the connection cannot be taken over", "error", err)
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Time{})
	if _, err := rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: " + UpgradeProtocol + "\r\n\r\n"); err != nil {
		return
	}
	if err := rw.Flush(); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() {
		// What the exam server already sent after its request is in the buffer.
		copyBuffered(agent, rw.Reader, conn)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(conn, agent)
		done <- struct{}{}
	}()
	<-done
}

func copyBuffered(dst net.Conn, buffered *bufio.Reader, src net.Conn) {
	if n := buffered.Buffered(); n > 0 {
		chunk, _ := buffered.Peek(n)
		if _, err := dst.Write(chunk); err != nil {
			return
		}
		_, _ = buffered.Discard(n)
	}
	_, _ = io.Copy(dst, src)
}

// Serve answers the API on listener until ctx ends.
func Serve(ctx context.Context, listener net.Listener, handler http.Handler) error {
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 16 << 10}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	err := server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
