package client

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/wailsapp/wails/v3/pkg/application"

	"exam-platform/shared/calc"
)

type Options struct {
	Server                                                       string
	OnCompletion, OnClose                                        func()
	Monitoring                                                   MonitorOptions
	Screenshots                                                  CaptureOptions
	Sound                                                        SoundOptions
	Debounce, Periodic, Poll, RequestTimeout, RetryMin, RetryMax time.Duration
	HTTPClient                                                   *http.Client
	// Workspace is how a workspace exam's page is told what its container does (terminal output and messages).
	Workspace WorkspaceOptions
	// Version is the application's release, stamped into the binary by the build ("v0.15.0"); "dev" when it was not.
	Version string
}

// Version is the application's release, shown on the login screen.
func (s *Service) Version() string {
	if s.options.Version == "" {
		return "dev"
	}
	return s.options.Version
}

func DefaultOptions() Options {
	return Options{Screenshots: DefaultCaptureOptions(), Monitoring: DefaultMonitorOptions(), Sound: DefaultSoundOptions(), Server: "http://127.0.0.1:8080", Debounce: 2 * time.Second, Periodic: 20 * time.Second, Poll: 3 * time.Second, RequestTimeout: 5 * time.Second, RetryMin: time.Second, RetryMax: 8 * time.Second}
}

type View struct {
	StatusAgeMillis   int64          `json:"status_age_millis"`
	StatusObservation uint64         `json:"status_observation"`
	TimeNotices       []TimeNotice   `json:"time_notices,omitempty"`
	RulesAccepted     bool           `json:"rules_accepted"`
	Monitoring        MonitoringView `json:"monitoring"`
	Capture           CaptureView    `json:"capture"`
	Sound             SoundReport    `json:"sound"`
	SoundNotice       *SoundNotice   `json:"sound_notice,omitempty"`
	Observation       uint64         `json:"observation"`
	Phase             string         `json:"phase"`
	Server            string         `json:"server"`
	Account           string         `json:"account"`
	StudentName       string         `json:"student_name,omitempty"`
	Exam              *Exam          `json:"exam,omitempty"`
	// Workspace is the student's workspace when the exam is a workspace exam, in place of its exercises.
	Workspace            *WorkspaceView    `json:"workspace,omitempty"`
	Answers              map[string]string `json:"answers,omitempty"`
	Revision             int64             `json:"revision"`
	AcknowledgedRevision int64             `json:"acknowledged_revision"`
	Saved                *Saved            `json:"saved,omitempty"`
	Status               *Status           `json:"status,omitempty"`
	TimingStale          bool              `json:"timing_stale"`
	SaveState            string            `json:"save_state"`
	SaveError            string            `json:"save_error"`
	StatusError          string            `json:"status_error"`
	Submitting           bool              `json:"submitting"`
	SubmitError          string            `json:"submit_error"`
	// Exercise is the exercise a forward-only student is on; Advancing means a move to the next one awaits the server.
	Exercise     int    `json:"exercise"`
	Advancing    bool   `json:"advancing"`
	AdvanceError string `json:"advance_error"`
	Final        *Final `json:"final,omitempty"`
	// Locked says that the exam is locked, since when and why; absent while it is not.
	Locked *Lock `json:"locked,omitempty"`
	// UnlockNote says that a proctor unlocked the exam; it is shown once, with the time given back.
	UnlockNote   string `json:"unlock_note,omitempty"`
	AddedSeconds int64  `json:"added_seconds,omitempty"`
}
type snapshot struct {
	answers  map[string]string
	revision int64
}

// advance is a forward-only student's request to leave exercise from, with the answers to save on the way.
type advance struct {
	snapshot
	from int
}
type Service struct {
	mu                                      sync.Mutex
	loginMu                                 sync.Mutex
	options                                 Options
	ctx                                     context.Context
	cancel                                  context.CancelFunc
	wg                                      sync.WaitGroup
	http                                    *http.Client
	wake, pollNow                           chan struct{}
	phase, server, account, token           string
	studentName                             string
	exam                                    *Exam
	answers                                 map[string]string
	revision, acknowledged, blockedRevision int64
	observation                             uint64
	saved                                   *Saved
	status                                  *Status
	statusObservedAt                        time.Time
	statusObservation                       uint64
	timeNoticeSequence                      uint64
	timeNotices                             []TimeNotice
	stale                                   bool
	statusError, saveError, submitError     string
	advanceError                            string
	inflight                                bool
	pendingSubmit                           *snapshot
	pendingAdvance                          *advance
	exercise                                int
	final                                   *Final
	// locked is the server's lock of the exam; the monitor knows the application's own lock as well (examLocked).
	locked       *Lock
	unlockNote   string
	addedSeconds int64
	// loadAfterUnlock says that a proctor unlocked an exam the application never had the questions of: it started on the
	// lock screen. The poll loads the exam until it succeeds, and the next snapshot hands it to the window (handOver).
	loadAfterUnlock, handOver      bool
	lastEdit, lastAttempt, retryAt time.Time
	backoff                        time.Duration
	monitor                        *monitor
	capture                        *captureManager
	sound                          *soundManager
	// workspace is the connection to the student's workspace, when the exam is a workspace exam; it does nothing otherwise.
	workspace *workspaceLink
	// calcAns is the scientific panel's last result, a number, a vector or a matrix, in memory only (D10); the
	// panel serves scientific and neural mode (Phase 7). It is cleared when the exam ends.
	calcAns calc.Quantity
	// calcAnsProgrammer is the programmer mode's ans with its kind: an integer's bits or a real's exact value; a
	// float64 cannot carry either exactly.
	calcAnsProgrammer calc.Value
	// tools is the calculator's own event queue (D12), separate from the monitor's focus queue.
	tools              *toolQueue
	completionNotified bool
	closeRequested     bool
	rulesAccepted      bool
}

func New(options Options) (*Service, error) {
	server, err := validateOptions(options)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{options: options, ctx: ctx, cancel: cancel, server: server, phase: "login", stale: true, wake: make(chan struct{}, 1), pollNow: make(chan struct{}, 1), blockedRevision: -1}
	s.http = options.HTTPClient
	if s.http == nil {
		s.http = newHTTPClient(options.RequestTimeout)
	}
	// Every request names the application and its release, which the server records with each heartbeat for the proctor.
	s.http = withUserAgent(s.http, "cbe-portal-student/"+s.Version())
	s.capture = newCaptureManager(s.ctx, s.http, options.Screenshots, options.RetryMin, options.RetryMax)
	// The student's own sound settings are recorded here, before anything can change them.
	s.sound = newSoundManager(options.Sound)
	s.sound.check()
	s.monitor = newMonitor(s.ctx, s.http, s.monitoring(options.Monitoring), options.RetryMin, options.RetryMax, s.pollNow)
	s.tools = newToolQueue(s.ctx, s.http, options.RetryMin, options.RetryMax)
	s.workspace = newWorkspaceLink(s.ctx, s.http, options.Workspace, options.RetryMin, options.RetryMax)
	s.wg.Add(4)
	go s.writeLoop()
	go s.pollLoop()
	go func() { defer s.wg.Done(); s.tools.run() }()
	go func() { defer s.wg.Done(); s.sound.run(s.ctx) }()
	return s, nil
}

// validateOptions checks the options a service is made with, and returns the server's address as the service keeps it.
func validateOptions(options Options) (string, error) {
	server, err := validateServer(options.Server)
	if err != nil {
		return "", err
	}
	if options.Debounce <= 0 || options.Periodic <= 0 || options.Poll <= 0 || options.RequestTimeout <= 0 || options.RetryMin <= 0 || options.RetryMax < options.RetryMin {
		return "", errors.New("Client intervals must be positive and retry bounds ordered.")
	}
	if err := options.Monitoring.validate(); err != nil {
		return "", err
	}
	if err := options.Sound.validate(); err != nil {
		return "", err
	}
	if options.Screenshots.Required && (options.Screenshots.Capture == nil || options.Screenshots.Test == nil || options.Screenshots.Permission == nil) {
		return "", errors.New("Required screenshot verification and capture adapters must be configured.")
	}
	if options.Screenshots.Capture != nil && (options.Screenshots.Timeout <= 0 || options.Screenshots.Lifetime < options.Screenshots.Timeout || options.Screenshots.Attempts < 1 || options.Screenshots.Attempts > 3 || options.Screenshots.MaxPending < 1 || options.Screenshots.MaxPending > 2) {
		return "", errors.New("Capture intervals/attempts/queue limits are invalid.")
	}
	return server, nil
}

// monitoring is the monitor's options: the given ones, with the sound checks, and with each callback the capture manager needs
// told first, then the given callback, if any.
func (s *Service) monitoring(monitoring MonitorOptions) MonitorOptions {
	monitoring.Sound = s.sound.report
	monitoring.SoundCheck = s.sound.refresh
	ack, captured := monitoring.OnLossAcknowledged, monitoring.OnCapture
	monitoring.OnCapture = func(i Incident, index int) {
		s.capture.start(i, index, s.monitor.view())
		if captured != nil {
			captured(i, index)
		}
	}
	monitoring.OnLossAcknowledged = func(i Incident) {
		s.capture.bind(i)
		if ack != nil {
			ack(i)
		}
	}
	recorded, lockShot, lockEnded := monitoring.OnLockRecorded, monitoring.OnLockCapture, monitoring.OnLockEnded
	monitoring.OnLockCapture = func(lock uint64, index, limit int) {
		s.capture.takeLockShot(lock, index, limit)
		if lockShot != nil {
			lockShot(lock, index, limit)
		}
	}
	monitoring.OnLockRecorded = func(lock uint64, event int64) {
		s.capture.bindLock(lock, event)
		if recorded != nil {
			recorded(lock, event)
		}
	}
	monitoring.OnLockEnded = func(lock uint64) {
		s.capture.lockEnded(lock)
		if lockEnded != nil {
			lockEnded(lock)
		}
	}
	away := monitoring.OnSessionAway
	monitoring.OnSessionAway = func(reason string) {
		s.capture.setSessionAway(reason)
		if away != nil {
			away(reason)
		}
	}
	return monitoring
}
func (s *Service) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	context.AfterFunc(ctx, s.cancel)
	return nil
}
func (s *Service) ServiceShutdown() error {
	_ = s.sound.restore()
	s.monitor.close()
	s.capture.close()
	s.workspace.close()
	s.cancel()
	s.wg.Wait()
	s.http.CloseIdleConnections()
	return nil
}
func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
func (s *Service) viewLocked(loaded bool) View {
	s.observation++
	s.syncWorkspace()
	v := View{Capture: s.capture.view(), Sound: s.sound.report(), SoundNotice: s.sound.latestNotice(), RulesAccepted: s.rulesAccepted, Monitoring: s.monitor.view(), Observation: s.observation, Phase: s.phase, Server: s.server, Account: s.account, StudentName: s.studentName, Revision: s.revision, AcknowledgedRevision: s.acknowledged, TimingStale: s.stale, SaveError: s.saveError, StatusError: s.statusError, SubmitError: s.submitError, Submitting: s.pendingSubmit != nil, Exercise: s.exercise, Advancing: s.pendingAdvance != nil, AdvanceError: s.advanceError, SaveState: "not_saved", UnlockNote: s.unlockNote, AddedSeconds: s.addedSeconds}
	if s.saved != nil {
		copy := *s.saved
		v.Saved = &copy
		v.SaveState = "saved"
	}
	if s.revision > s.acknowledged {
		v.SaveState = "pending"
	}
	if s.saveError != "" {
		v.SaveState = "failed"
	}
	if s.inflight {
		v.SaveState = "saving"
	}
	if s.status != nil {
		copy := *s.status
		v.Status = &copy
		v.StatusObservation = s.statusObservation
		if !s.statusObservedAt.IsZero() {
			v.StatusAgeMillis = max(0, time.Since(s.statusObservedAt).Milliseconds())
		}
		v.TimeNotices = slices.Clone(s.timeNotices)
	}
	if s.final != nil {
		copy := *s.final
		v.Final = &copy
	}
	if s.phase != "complete" {
		// The lock screen shows the server's lock, or the application's own while the server has not reported it yet.
		if s.locked != nil {
			copy := *s.locked
			v.Locked = &copy
		} else if v.Monitoring.Locked {
			v.Locked = &Lock{Reason: v.Monitoring.LockReason}
			if v.Monitoring.LockSince != nil {
				v.Locked.Since = *v.Monitoring.LockSince
			}
		}
	}
	if v.Locked != nil {
		// The note of an earlier unlock is over once the exam is locked again.
		v.UnlockNote, v.AddedSeconds = "", 0
	}
	v.Workspace = s.workspace.view()
	if loaded && s.exam != nil {
		// The exam never changes once loaded, so the copy may share its content.
		copy := *s.exam
		v.Exam = &copy
		v.Answers = maps.Clone(s.answers)
	}
	return v
}
func (s *Service) Snapshot() View {
	s.mu.Lock()
	defer s.mu.Unlock()
	view := s.viewLocked(s.handOver)
	s.handOver = false
	return view
}

// examLocked says whether the exam is locked: by the server, or by the application itself before the server knows.
func (s *Service) examLocked() bool { return s.locked != nil || s.monitor.isLocked() }

// RequestNetworkLock locks the exam at the student's request while the server is out of reach, so they can go and reconnect
// to the exam network without the alarm. The exam time keeps running, and only a proctor can unlock the exam.
func (s *Service) RequestNetworkLock() (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.phase != "exam" || s.examLocked() {
		return s.viewLocked(false), errors.New("The exam cannot be locked this way now.")
	}
	err := s.monitor.requestNetworkLock()
	return s.viewLocked(false), err
}
func (s *Service) callContext(ctx context.Context) (context.Context, func()) {
	request, cancel := context.WithCancel(s.ctx)
	stop := context.AfterFunc(ctx, cancel)
	if ctx.Err() != nil {
		cancel()
	}
	return request, func() { stop(); cancel() }
}
func (s *Service) Login(ctx context.Context, server, account, pin string) (View, error) {
	if !s.loginMu.TryLock() {
		return View{}, errors.New("A login or load is already running.")
	}
	defer s.loginMu.Unlock()
	base, account, err := loginInput(server, account, pin)
	if err != nil {
		return View{}, err
	}
	if err := s.loginAllowed(); err != nil {
		return View{}, err
	}
	request, cancel := s.callContext(ctx)
	defer cancel()
	// A real screenshot is taken before the server is asked for a session: no deadline starts while the student is still
	// answering the system's capture permission dialog. Neither the service lock nor the monitor's is held meanwhile.
	if s.capture.options.Required {
		if err := s.capture.admit(request); err != nil {
			return View{}, err
		}
	}
	var reply loginReply
	asked := time.Now()
	err = requestJSON(request, s.http, base, "", http.MethodPost, "/login", struct {
		Account string `json:"account_number"`
		PIN     string `json:"exam_pin"`
	}{account, pin}, &reply)
	if err != nil {
		return View{}, err
	}
	if reply.Token == "" || reply.SessionID == "" || reply.DeadlineAt.IsZero() || reply.ServerTime.IsZero() {
		return View{}, errors.New("Login response is invalid. Retry login to resume; the server may have started the session.")
	}
	s.startSession(base, account, reply, asked)
	return s.load(request)
}

// loginInput checks what the student typed to log in, and returns the server's address as the service keeps it and the
// account without the spaces around it.
func loginInput(server, account, pin string) (string, string, error) {
	base, err := validateServer(server)
	if err != nil {
		return "", "", err
	}
	account = strings.TrimSpace(account)
	if account == "" || strings.TrimSpace(pin) == "" || !utf8.ValidString(account) || !utf8.ValidString(pin) {
		return "", "", errors.New("Account number and exam PIN are required.")
	}
	return base, account, nil
}

// loginAllowed refuses a login before the student acknowledged the monitoring disclosure, or while a session is open.
func (s *Service) loginAllowed() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.rulesAccepted {
		return errors.New("Read and acknowledge the monitoring disclosure before login.")
	}
	if s.token != "" {
		return errors.New("A session is already open. Retry loading it instead of logging in again.")
	}
	return nil
}

// startSession takes the session the server opened, in the answer to a login asked for at asked: the service, the capture
// manager, the sound, the monitor and the calculator's queue work for it from now on, and the exam is loaded next.
func (s *Service) startSession(base, account string, reply loginReply, asked time.Time) {
	// Older servers don't send roster identity; the accepted account number is still available.
	if reply.AccountNumber != "" {
		account = reply.AccountNumber
	}
	s.mu.Lock()
	s.server, s.account, s.token, s.phase = base, account, reply.Token, "loading"
	s.studentName = reply.StudentName
	s.mu.Unlock()
	s.capture.auth(base, reply.Token)
	if s.options.Monitoring.OnParticipation != nil {
		s.options.Monitoring.OnParticipation()
	}
	if reply.MinVolumePercent != nil {
		s.sound.activate(*reply.MinVolumePercent)
	}
	s.monitor.setRemoteTools(reply.RemoteTools)
	s.monitor.start(base, reply.Token, reply.Policy)
	s.monitor.setNetworkLocksLeft(reply.NetworkLocksLeft, asked)
	s.tools.start(base, reply.Token)
	s.mu.Lock()
	s.locked = reply.Locked
	s.monitor.setServerLock(reply.Locked, asked)
	s.mu.Unlock()
}
func (s *Service) RetryLoad(ctx context.Context) (View, error) {
	if !s.loginMu.TryLock() {
		return View{}, errors.New("A login or load is already running.")
	}
	defer s.loginMu.Unlock()
	s.mu.Lock()
	ready := s.phase == "loading" && s.token != ""
	s.mu.Unlock()
	if !ready {
		return View{}, errors.New("No pending session to load.")
	}
	request, cancel := s.callContext(ctx)
	defer cancel()
	return s.load(request)
}
func (s *Service) load(ctx context.Context) (View, error) {
	defer s.notifyCompletion()
	s.mu.Lock()
	base, token := s.server, s.token
	s.mu.Unlock()
	l := s.fetchLoad(ctx, base, token)
	s.mu.Lock()
	defer s.mu.Unlock()
	if l.statusErr != nil {
		s.stale = true
		s.statusError = l.statusErr.Error()
		return s.viewLocked(true), l.statusErr
	}
	s.takeStatusLocked(l.status, l.observedAt)
	if finalStatus(l.status.State) {
		s.monitor.stop("Session finalized; ordinary telemetry stopped.")
	}
	s.locked = l.status.Locked
	s.monitor.setServerLock(l.status.Locked, l.observedAt)
	if l.examErr != nil {
		return s.examRefusedLocked(l.examErr, l.status)
	}
	if l.workErr != nil {
		return s.viewLocked(true), l.workErr
	}
	if l.work != nil && l.exam.ID != "" && len(l.exam.Content.Exercises) == 0 {
		s.exam = &l.exam.Exam
		s.answers = map[string]string{}
		s.saved = nil
		s.phase = "exam"
		s.lastAttempt = time.Now()
		s.workspace.configure(base, token, l.work)
		s.showExamLocked(l.status)
		return s.viewLocked(true), nil
	}
	answers, err := examAnswers(l.exam)
	if err != nil {
		return s.viewLocked(true), err
	}
	s.exam = &l.exam.Exam
	s.answers = answers
	s.saved = l.exam.Latest
	s.exercise = max(s.exercise, l.exam.CurrentExercise)
	s.phase = "exam"
	s.lastAttempt = time.Now()
	s.showExamLocked(l.status)
	return s.viewLocked(true), nil
}

// loaded is what a load asked the server for: the exam, the session's status and, for an exam without exercises, its
// workspace, each with the error it came with.
type loaded struct {
	exam                        examReply
	status                      Status
	observedAt                  time.Time
	work                        *workspaceReply
	examErr, statusErr, workErr error
}

// fetchLoad asks the server for the exam and the session's status, and for the workspace of an exam that has no exercises:
// an exam with none is a workspace exam, or a mistake, and the server says which.
func (s *Service) fetchLoad(ctx context.Context, base, token string) loaded {
	var l loaded
	l.examErr = requestJSON(ctx, s.http, base, token, http.MethodGet, "/exam", nil, &l.exam)
	l.observedAt = time.Now()
	l.statusErr = requestJSON(ctx, s.http, base, token, http.MethodGet, "/session-status", nil, &l.status)
	if l.statusErr == nil {
		l.statusErr = validateStatus(l.status)
	}
	if l.examErr == nil && l.statusErr == nil && len(l.exam.Content.Exercises) == 0 {
		l.work, l.workErr = s.fetchWorkspace(ctx, base, token)
	}
	return l
}

// takeStatusLocked takes a status the server sent: its timing, the monitoring policy and the student's network locks left.
// The timing is no longer stale.
func (s *Service) takeStatusLocked(status Status, observedAt time.Time) {
	s.observeStatus(status, observedAt)
	s.monitor.setPolicy(status.Policy)
	s.monitor.setNetworkLocksLeft(status.NetworkLocksLeft, observedAt)
	s.stale = false
	s.statusError = ""
}

// examRefusedLocked is what a load shows when the server did not send the exam: the end of a session that is over, the lock
// screen of an exam that is locked, or else the error.
func (s *Service) examRefusedLocked(err error, status Status) (View, error) {
	if finalStatus(status.State) {
		s.phase = "complete"
		s.calcAns, s.calcAnsProgrammer = calc.Quantity{}, calc.Value{} // the exam ended: the calculator's ans goes with it (D11)
		return s.viewLocked(true), nil
	}
	if failureCode(err) == 423 {
		// The exam is locked: the questions are not sent while it is, and the lock screen takes their place.
		if s.locked == nil {
			// Locked between the two requests; the next status says since when and why.
			s.locked = &Lock{Since: time.Now()}
		}
		s.phase = "locked"
		return s.viewLocked(true), nil
	}
	return s.viewLocked(true), err
}

// showExamLocked shows the exam a load brought: complete when the session is over, the lock screen while it is locked, and
// otherwise the exam. The poll is woken to bring the status up to date.
func (s *Service) showExamLocked(status Status) {
	if finalStatus(status.State) {
		s.phase = "complete"
		s.calcAns, s.calcAnsProgrammer = calc.Quantity{}, calc.Value{} // the exam ended: the calculator's ans goes with it (D11)
	}
	if s.locked != nil {
		s.phase = "locked"
	}
	signal(s.pollNow)
}

// examAnswers checks the question exam a load received and returns its answers, one for each answer field: every field must
// have a name, and a name of its own.
func examAnswers(reply examReply) (map[string]string, error) {
	exercises := len(reply.Content.Exercises)
	if reply.ID == "" || exercises == 0 || reply.Answers == nil || reply.Navigation != "free" && reply.Navigation != "forward_only" || reply.CurrentExercise < 0 || reply.CurrentExercise >= exercises {
		return nil, errors.New("Exam response is invalid. Retry loading the session.")
	}
	if reply.Latest != nil && (reply.Latest.Sequence <= 0 || reply.Latest.SavedAt.IsZero()) {
		return nil, errors.New("Saved version metadata is invalid.")
	}
	answers := map[string]string{}
	for _, exercise := range reply.Content.Exercises {
		slots := slices.Clone(exercise.Slots)
		for _, item := range exercise.Items {
			slots = append(slots, item.Slots...)
		}
		for _, slot := range slots {
			if slot.ID == "" {
				return nil, errors.New("Exam answer field identity is invalid.")
			}
			if _, duplicate := answers[slot.ID]; duplicate {
				return nil, errors.New("Exam answer field identity is duplicated.")
			}
			answers[slot.ID] = reply.Answers[slot.ID]
		}
	}
	return answers, nil
}
func (s *Service) checkAnswers(answers map[string]string) (map[string]string, error) {
	if s.exam == nil || answers == nil {
		return nil, errors.New("Exam answers are not loaded.")
	}
	slots := s.exam.slotExercises()
	copy := make(map[string]string, len(slots))
	for id := range slots {
		copy[id] = answers[id]
	}
	for id, text := range answers {
		if _, ok := copy[id]; !ok || !utf8.ValidString(text) {
			return nil, errors.New("Answer identity or text is invalid.")
		}
	}
	return copy, nil
}
func (s *Service) UpdateAnswers(answers map[string]string, revision int64) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.examLocked() {
		return s.viewLocked(false), errors.New("Your exam is locked. Call your instructor.")
	}
	if s.phase != "exam" || s.pendingSubmit != nil || s.pendingAdvance != nil {
		return s.viewLocked(false), errors.New("Editing is locked while submitted, or while submitting or moving on is pending.")
	}
	if revision < 1 || revision > 9007199254740991 {
		return s.viewLocked(false), errors.New("Editor revision is invalid.")
	}
	if revision <= s.revision {
		return s.viewLocked(false), nil
	}
	copy, err := s.checkAnswers(answers)
	if err != nil {
		return s.viewLocked(false), err
	}
	s.answers, s.revision, s.lastEdit = copy, revision, time.Now()
	s.saveError = ""
	s.blockedRevision = -1
	signal(s.wake)
	return s.viewLocked(false), nil
}
func (s *Service) Submit(answers map[string]string, revision int64) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pendingSubmit != nil {
		return s.viewLocked(false), nil
	}
	if s.examLocked() {
		return s.viewLocked(false), errors.New("Your exam is locked. Call your instructor.")
	}
	if s.phase != "exam" || s.pendingAdvance != nil || revision < s.revision || revision < 0 || revision > 9007199254740991 {
		return s.viewLocked(false), errors.New("Submission is locked or the editor snapshot is stale.")
	}
	copy, err := s.checkAnswers(answers)
	if err != nil {
		return s.viewLocked(false), err
	}
	s.answers, s.revision = copy, revision
	s.pendingSubmit = &snapshot{maps.Clone(copy), revision}
	s.retryAt = time.Time{}
	s.submitError = ""
	s.saveError = ""
	s.backoff = 0
	signal(s.wake)
	return s.viewLocked(false), nil
}

// Advance saves the answers and moves a forward-only student from exercise from to the next one. Once the server confirms,
// the student cannot return. Editing is locked until then; a request that cannot be confirmed is retried with the same
// snapshot, which the server accepts only once.
func (s *Service) Advance(answers map[string]string, revision int64, from int) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pendingAdvance != nil {
		return s.viewLocked(false), nil
	}
	if s.examLocked() {
		return s.viewLocked(false), errors.New("Your exam is locked. Call your instructor.")
	}
	if s.phase != "exam" || s.pendingSubmit != nil || s.exam == nil || !s.exam.forwardOnly() {
		return s.viewLocked(false), errors.New("Moving to the next exercise is not available now.")
	}
	if from != s.exercise || from >= len(s.exam.Content.Exercises)-1 {
		return s.viewLocked(false), errors.New("The exam is no longer on that exercise.")
	}
	if revision < s.revision || revision < 0 || revision > 9007199254740991 {
		return s.viewLocked(false), errors.New("The editor snapshot is stale.")
	}
	copy, err := s.checkAnswers(answers)
	if err != nil {
		return s.viewLocked(false), err
	}
	s.answers, s.revision = copy, revision
	s.pendingAdvance = &advance{snapshot{maps.Clone(copy), revision}, from}
	s.retryAt = time.Time{}
	s.advanceError = ""
	s.saveError = ""
	s.backoff = 0
	signal(s.wake)
	return s.viewLocked(false), nil
}
func (s *Service) Retry() {
	s.mu.Lock()
	s.retryAt = time.Now()
	s.blockedRevision = -1
	s.mu.Unlock()
	signal(s.wake)
	signal(s.pollNow)
}

func (s *Service) writeLoop() {
	defer s.wg.Done()
	interval := min(s.options.Debounce/4, 100*time.Millisecond)
	if interval < time.Millisecond {
		interval = time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.wake:
		case <-ticker.C:
		}
		s.writeOnce()
	}
}
func (s *Service) writeOnce() {
	defer s.notifyCompletion()
	s.mu.Lock()
	w, due := s.nextWriteLocked(time.Now())
	s.mu.Unlock()
	if !due {
		return
	}
	reply, err := s.sendWrite(w)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inflight = false
	if err != nil {
		s.writeFailedLocked(w, err)
		return
	}
	s.writeDoneLocked(w, reply)
}

// write is one write of the answers: the submission, a forward-only student's move to the next exercise from the exercise
// from, or an autosave.
type write struct {
	submit, moving bool
	work           snapshot
	from           int
	base, token    string
}

// writeReply is what the server answered to a write: the version it saved, or the final version of a submission, or the
// exercise a move took the student to.
type writeReply struct {
	saved Saved
	final Final
	moved advanceReply
}

// nextWriteLocked is the write due at now, if any: a pending submission first, then a pending move, then an autosave of
// answers the server has not acknowledged, once the student paused typing or the periodic save is due. Nothing is due before
// a retry's time or while the exam is loading. The write it returns is in flight.
func (s *Service) nextWriteLocked(now time.Time) (write, bool) {
	if s.token == "" || s.exam == nil || s.phase == "loading" || !s.retryAt.IsZero() && now.Before(s.retryAt) {
		return write{}, false
	}
	w := write{submit: s.pendingSubmit != nil, base: s.server, token: s.token}
	w.moving = !w.submit && s.pendingAdvance != nil && s.phase == "exam"
	if !w.submit && !w.moving && (s.phase != "exam" || s.revision <= s.acknowledged || s.revision == s.blockedRevision || now.Sub(s.lastEdit) < s.options.Debounce && now.Sub(s.lastAttempt) < s.options.Periodic && s.retryAt.IsZero()) {
		return write{}, false
	}
	switch {
	case w.submit:
		w.work = *s.pendingSubmit
	case w.moving:
		w.work, w.from = s.pendingAdvance.snapshot, s.pendingAdvance.from
	default:
		w.work = snapshot{maps.Clone(s.answers), s.revision}
	}
	s.inflight = true
	s.lastAttempt = now
	return w, true
}

// sendWrite sends a write and checks what the server answered.
func (s *Service) sendWrite(w write) (writeReply, error) {
	var reply writeReply
	path := "/autosave"
	var input, output any = struct {
		Answers map[string]string `json:"answers"`
	}{w.work.answers}, &reply.saved
	switch {
	case w.submit:
		path, output = "/submit", &reply.final
	case w.moving:
		path = "/advance"
		input = struct {
			Answers map[string]string `json:"answers"`
			From    int               `json:"from_exercise"`
		}{w.work.answers, w.from}
		output = &reply.moved
	}
	err := requestJSON(s.ctx, s.http, w.base, w.token, http.MethodPost, path, input, output)
	if err == nil && !reply.valid(w) {
		err = &apiFailure{message: "Write response is invalid. Acknowledgment is unavailable."}
	}
	return reply, err
}

// valid says whether the reply answers w: a submission must come back final, a move at the next exercise, and each with the
// version it saved.
func (r writeReply) valid(w write) bool {
	switch {
	case w.submit:
		return r.final.VersionID > 0 && r.final.Sequence > 0 && !r.final.SubmittedAt.IsZero() && finalStatus(r.final.Status)
	case w.moving:
		return r.moved.CurrentExercise == w.from+1 && r.moved.Sequence > 0 && !r.moved.SavedAt.IsZero()
	default:
		return r.saved.Sequence > 0 && !r.saved.SavedAt.IsZero()
	}
}

// writeFailedLocked handles a write the server did not take. A locked exam keeps the answers for after the unlock. Otherwise
// the error is shown; an error worth retrying is retried after a growing wait, and any other ends that write. A refused
// authorization makes the timing stale until a status confirms the session.
func (s *Service) writeFailedLocked(w write, err error) {
	if failureCode(err) == 423 {
		// The exam is locked: nothing is lost. The answers stay and are sent once a proctor unlocks the exam; the next
		// status says since when and why.
		if s.locked == nil {
			s.locked = &Lock{Since: time.Now()}
		}
		s.phase = "locked"
		s.retryAt = time.Now().Add(s.options.Poll)
		signal(s.pollNow)
		return
	}
	switch {
	case w.submit:
		s.submitError = err.Error()
	case w.moving:
		s.advanceError = err.Error()
	default:
		s.saveError = err.Error()
	}
	if retryable(err) {
		s.backoff = min(max(s.backoff*2, s.options.RetryMin), s.options.RetryMax)
		s.retryAt = time.Now().Add(s.backoff)
	} else {
		s.retryAt = time.Time{}
		switch {
		case w.submit:
			s.blockedRevision = w.work.revision
			s.pendingSubmit = nil
		case w.moving:
			// The server refused to move on (it may already have the student elsewhere); editing resumes and the next
			// status poll brings the exercise up to date.
			s.pendingAdvance = nil
			signal(s.pollNow)
		default:
			s.blockedRevision = w.work.revision
		}
	}
	if failureCode(err) == 403 || failureCode(err) == 401 {
		s.stale = true
		signal(s.pollNow)
	}
}

// writeDoneLocked takes what the server answered to a write: a submission ends the exam, a move takes the student to the next
// exercise, and each acknowledges the answers it sent.
func (s *Service) writeDoneLocked(w write, reply writeReply) {
	s.retryAt = time.Time{}
	s.backoff = 0
	s.saveError = ""
	s.submitError = ""
	s.advanceError = ""
	switch {
	case w.submit:
		final := reply.final
		s.final = &final
		s.monitor.stop("Session finalized; ordinary telemetry stopped.")
		s.phase = "complete"
		s.calcAns, s.calcAnsProgrammer = calc.Quantity{}, calc.Value{} // the exam ended: the calculator's ans goes with it (D11)
		s.pendingSubmit = nil
		// A final response may select earlier expiry/proctor work, not this local snapshot.
		signal(s.pollNow)
	case w.moving:
		s.saved = &Saved{Sequence: reply.moved.Sequence, SavedAt: reply.moved.SavedAt}
		s.acknowledged = max(s.acknowledged, w.work.revision)
		s.exercise = max(s.exercise, reply.moved.CurrentExercise)
		s.pendingAdvance = nil
	default:
		saved := reply.saved
		s.saved = &saved
		s.acknowledged = max(s.acknowledged, w.work.revision)
	}
}
func (s *Service) pollLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(s.options.Poll)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.pollNow:
		case <-ticker.C:
		}
		s.pollOnce()
	}
}
func (s *Service) pollOnce() {
	defer s.notifyCompletion()
	s.mu.Lock()
	if s.phase != "loading" {
		// A load by hand already brought the exam back.
		s.loadAfterUnlock = false
	}
	if s.token == "" || s.phase == "loading" && !s.loadAfterUnlock {
		s.mu.Unlock()
		return
	}
	if s.loadAfterUnlock {
		s.mu.Unlock()
		s.loadUnlockedExam()
		return
	}
	base, token := s.server, s.token
	checkCapture := s.phase != "complete" && s.options.Screenshots.Required
	s.mu.Unlock()
	if checkCapture {
		s.capture.permission(false)
	}
	var status Status
	observedAt := time.Now()
	err := requestJSON(s.ctx, s.http, base, token, http.MethodGet, "/session-status", nil, &status)
	if err == nil {
		err = validateStatus(status)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.stale = true
		s.statusError = err.Error()
		return
	}
	if s.phase == "complete" && !finalStatus(status.State) {
		return
	}
	previousDeadline := time.Time{}
	if s.status != nil {
		previousDeadline, _ = ownTimes(*s.status)
	}
	s.takeStatusLocked(status, observedAt)
	defer s.syncWorkspace()
	s.followStatusLocked(status, previousDeadline, observedAt)
}

// followStatusLocked follows what a polled status, asked for at askedAt, says: the exercise a forward-only student is on, and the
// end of the exam, its lock, or a proctor's unlock. previousDeadline is the deadline before this status, or zero.
func (s *Service) followStatusLocked(status Status, previousDeadline, askedAt time.Time) {
	// The server only ever moves a student forward, so a status read before an advance was confirmed cannot move them back.
	if s.exam != nil && s.exam.forwardOnly() && status.CurrentExercise < len(s.exam.Content.Exercises) {
		s.exercise = max(s.exercise, status.CurrentExercise)
	}
	switch {
	case finalStatus(status.State):
		// The end of the exam ends its lock too: a time that ran out while the exam was locked is no unlock.
		s.locked = nil
		s.monitor.stop("Session finalized; ordinary telemetry stopped.")
		s.phase = "complete"
		s.calcAns, s.calcAnsProgrammer = calc.Quantity{}, calc.Value{} // the exam ended: the calculator's ans goes with it (D11)
		signal(s.wake)
	case status.Locked != nil:
		if s.locked == nil {
			s.unlockNote, s.addedSeconds = "", 0
		}
		s.locked = status.Locked
		s.monitor.setServerLock(status.Locked, askedAt)
		s.phase = "locked"
	default:
		// The monitor tells whether this status ended the lock: one asked for before the server had the lock on its record says
		// nothing of it, and the lock may be one no status has shown, known from the answer to the report of it. A lock a status
		// showed that the monitor no longer has is over too.
		if s.monitor.setServerLock(nil, askedAt) || s.locked != nil && !s.monitor.isLocked() {
			s.unlockedLocked(status, previousDeadline)
		}
	}
}

// unlockedLocked brings the exam back after a proctor unlocked it, and says how much time was given back: how far the
// deadline moved.
func (s *Service) unlockedLocked(status Status, previousDeadline time.Time) {
	s.locked = nil
	s.unlockNote, s.addedSeconds = "Unlocked by your instructor", 0
	if !previousDeadline.IsZero() {
		deadline, _ := ownTimes(status)
		s.addedSeconds = max(0, int64(deadline.Sub(previousDeadline)/time.Second))
	}
	if s.exam == nil {
		// The application started on the lock screen and never had the questions: the server sends them now.
		s.phase, s.loadAfterUnlock = "loading", true
		signal(s.pollNow)
		return
	}
	// The questions and the unsaved answers were kept: the exam comes back where the student was.
	s.phase = "exam"
	signal(s.wake)
}

// loadUnlockedExam loads the exam after a proctor unlocked it, for an application that started on the lock screen. A failure
// is retried on the next poll, and the student can retry it by hand.
func (s *Service) loadUnlockedExam() {
	if !s.loginMu.TryLock() {
		return
	}
	defer s.loginMu.Unlock()
	request, cancel := s.callContext(s.ctx)
	defer cancel()
	s.load(request)
	s.mu.Lock()
	s.loadAfterUnlock = s.phase == "loading"
	s.handOver = s.exam != nil
	s.mu.Unlock()
}
