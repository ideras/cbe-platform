package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"exam-platform/internal/clock"
	"exam-platform/internal/domain"
)

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrInvalidToken       = errors.New("invalid session token")
	ErrAdmissionClosed    = errors.New("exam admission is closed")
	ErrExamEnded          = errors.New("this exam has ended")
	ErrAlreadySubmitted   = errors.New("session already submitted")
	ErrNoCurrentExam      = errors.New("no current exam is available")
)

type SessionTransaction interface {
	Exam(context.Context, string) (domain.Exam, error)
	SetExamEndTime(context.Context, string, *time.Time) error
	SetGraceUntil(context.Context, string, time.Time) error
	AddExamGrace(context.Context, string, int64) error
	// CurrentExam is the exam the proctor published and the class admitted to it, or "" for both when admission is closed.
	CurrentExam(context.Context) (string, string, error)
	// ClassStudentName returns the roster name, or domain.ErrNotFound when the account is not in the class.
	ClassStudentName(ctx context.Context, classID, account string) (string, error)
	SessionByAccount(context.Context, string, string) (domain.Session, error)
	SessionByToken(context.Context, string) (domain.Session, error)
	InsertSession(context.Context, domain.Session) error
	EnterGrace(context.Context, string) (bool, error)
	// AdvanceExercise moves an unfinished session from the given exercise to the next; false means it was elsewhere.
	AdvanceExercise(context.Context, string, int) (bool, error)
	AddEvent(context.Context, domain.Event) error
	UnfinishedSessions(context.Context) ([]domain.Session, error)
	SessionByID(context.Context, string) (domain.Session, error)
	AppendVersion(context.Context, string, domain.Answers, time.Time) (domain.Version, error)
	LatestVersion(context.Context, string) (domain.Version, error)
	Version(context.Context, string, int64) (domain.Version, error)
	VersionMetadata(context.Context, string, int64) (domain.Version, error)
	Finalize(context.Context, string, int64, domain.SessionStatus, time.Time) error
	RecordEvent(context.Context, domain.Event) (int64, error)
	LatestFocusEvent(context.Context, string) (domain.Event, error)
	// LatestRemoteEvent is the latest report of what the student application found that shows the computer is watched or controlled
	// from elsewhere, made since the session's latest login; domain.ErrNotFound when there is none.
	LatestRemoteEvent(context.Context, string) (domain.Event, error)
	EverOverdue(context.Context, string) (bool, error)
	SetNetworkGap(context.Context, string, time.Time) error
	// TouchHeartbeat records a heartbeat: the session, hostname, remote address, application release, sound and time.
	TouchHeartbeat(context.Context, string, string, string, string, domain.Sound, time.Time) error
	StudentsWithoutSession(context.Context, string) ([]domain.Student, error)
	ProctorSessions(context.Context, string) ([]domain.ProctorRecord, error)
	ProctorSession(context.Context, string) (domain.ProctorRecord, error)
	LatestReportedFocus(context.Context, string) (domain.Event, error)
	FocusInterrupted(context.Context, string, int64) (bool, error)
	FinalizationEvent(context.Context, string) (domain.Event, error)
	HistoryWatermark(context.Context, string) (domain.TimelineWatermark, error)
	// HistoryPage returns bounded candidates; version answers are hydrated on demand.
	HistoryPage(context.Context, string, domain.TimelinePosition, domain.TimelineWatermark, int) ([]domain.HistoryRecord, error)
	// Settings reads the monitoring settings of the server; the zero policy means none are stored.
	Settings(context.Context) (domain.Policy, time.Time, error)
	// SaveSettings stores the monitoring settings of the server.
	SaveSettings(context.Context, domain.Policy, time.Time) error
	// AverageScreenshotBytes is the mean size of the stored screenshots; nil when there are none.
	AverageScreenshotBytes(context.Context) (*int64, error)
	// LockSession locks a running session; false means it was locked already or is over. A counted lock is one of the requests the
	// student is allowed to make, and adds to the session's count of them.
	LockSession(context.Context, string, time.Time, string, bool) (bool, error)
	// UnlockSession lifts the lock and moves the deadline and grace; false means it was not locked or is over.
	UnlockSession(context.Context, string, time.Time, time.Time, time.Time) (bool, error)
	// LatestLockEvent is the record of the session's latest lock.
	LatestLockEvent(context.Context, string) (domain.Event, error)
	// LatestGap is the session's latest network gap, when it began and, once contact is back, when that was; domain.ErrNotFound when
	// it had none.
	LatestGap(context.Context, string) (domain.NetworkGap, error)
	// FocusEventAtLock is the focus state the session was in when it was last locked.
	FocusEventAtLock(context.Context, string) (domain.Event, error)
	// LockHistories reads the locks and unlocks of every session of an exam, keyed by session.
	LockHistories(context.Context, string) (map[string][]domain.LockRecord, error)
	// LoginGate reads from the event log when the session was last logged in to, the logins refused since, and a release
	// no login has used yet.
	LoginGate(context.Context, string) (domain.LoginGate, error)
	// RotateToken gives the session a new token, which ends the use of the old one.
	RotateToken(ctx context.Context, sessionID, token string) error
}

type SessionRepository interface {
	WithSessionTransaction(context.Context, func(SessionTransaction) error) error
}

// Sessions runs the students' sessions. The monitoring settings are read from the store: a session follows the copy it took
// at login, and the proctor's Settings apply to the exams published afterwards.
type Sessions struct {
	repository SessionRepository
	clock      clock.Clock
	limits     AnswerLimits
}

func NewSessions(repository SessionRepository, clock clock.Clock) *Sessions {
	return &Sessions{repository: repository, clock: clock, limits: DefaultAnswerLimits()}
}

func NewSessionsWithLimits(repository SessionRepository, clock clock.Clock, limits AnswerLimits) (*Sessions, error) {
	if err := limits.Validate(); err != nil {
		return nil, err
	}
	s := NewSessions(repository, clock)
	s.limits = limits
	return s, nil
}

type LoginResult struct {
	Policy        ClientPolicy
	Token         string
	SessionID     string
	AccountNumber string
	StudentName   string
	DeadlineAt    time.Time
	ServerTime    time.Time
	// MinVolumePercent is the exam's required minimum system volume (0 = leave the student's volume alone).
	MinVolumePercent int
	// Locked says that the session is locked, since when and why; nil while it is not.
	Locked *LockInfo
	// NetworkLocksLeft is how many more times the student may lock the exam themselves to reconnect to the network.
	NetworkLocksLeft int
	// RemoteTools are the names of the programs the application looks for while the exam runs.
	RemoteTools []string
}

// LockInfo says that a session is locked, since when and why.
type LockInfo struct {
	Since  time.Time `json:"since"`
	Reason string    `json:"reason"`
	// EventID is the record of the lock in the session's history, which the student application sends the screenshots of the
	// lock under. Only what a student is told carries it.
	EventID int64 `json:"event_id,omitempty"`
}

// lockInfo is the lock of a session, or nil when it is not locked.
func lockInfo(session domain.Session) *LockInfo {
	if session.LockedAt == nil {
		return nil
	}
	return &LockInfo{Since: *session.LockedAt, Reason: session.LockReason}
}

// lockInfoForStudent is the lock of a session with its record, for what the student application is told. It costs a lookup, so the
// worker's tick and the proctor's operations, which only need to know whether the session is locked, do not ask for it.
func lockInfoForStudent(ctx context.Context, tx SessionTransaction, session domain.Session) (*LockInfo, error) {
	info := lockInfo(session)
	if info == nil {
		return nil, nil
	}
	event, err := tx.LatestLockEvent(ctx, session.ID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, err
	}
	if err == nil {
		info.EventID = event.ID
	}
	return info, nil
}

type Principal struct {
	FinalReason string
	Policy      ClientPolicy
	Session     domain.Session
	Lifecycle   domain.Lifecycle
	ServerTime  time.Time
	// Locked says that the exam is locked, since when and why; nil while it is not.
	Locked *LockInfo
	// NetworkLocksLeft is how many more times the student may lock the exam themselves to reconnect to the network.
	NetworkLocksLeft int
}

func (s *Sessions) Login(ctx context.Context, accountNumber, pin string) (LoginResult, error) {
	accountNumber = strings.TrimSpace(accountNumber)
	var result LoginResult
	var decisionErr error
	err := s.repository.WithSessionTransaction(ctx, func(tx SessionTransaction) error {
		now := s.clock.Now().UTC()
		exam, studentName, err := loginExam(ctx, tx, accountNumber, pin)
		if err != nil {
			return err
		}
		session, resumed, err := openSession(ctx, tx, exam, accountNumber, now)
		if err != nil {
			return err
		}
		principal, _, err := s.reconcileSession(ctx, tx, session, now)
		if err != nil {
			return err
		}
		if principal.Lifecycle.Status == domain.Submitted || principal.Lifecycle.Status == domain.ForceSubmitted {
			// Commit any overdue grace transition even though this login is rejected.
			decisionErr = ErrAlreadySubmitted
			return nil
		}
		released := false
		if resumed {
			outcome, err := resumeSession(ctx, tx, principal.Session, now)
			if err != nil {
				return err
			}
			if outcome.refused != nil {
				// The refusal is recorded for the proctor: the transaction still commits, as it does for a login to a
				// submitted session.
				decisionErr = outcome.refused
				return nil
			}
			session.Token, released = outcome.token, outcome.released
		}
		if err := recordLogin(ctx, tx, session.ID, resumed, released, now); err != nil {
			return err
		}
		deadline, _ := principal.Session.EffectiveTimes()
		if principal.Locked, err = lockInfoForStudent(ctx, tx, principal.Session); err != nil {
			return err
		}
		result = LoginResult{Policy: principal.Policy, Token: session.Token, SessionID: session.ID,
			AccountNumber: session.AccountNumber, StudentName: studentName, DeadlineAt: deadline, ServerTime: now,
			MinVolumePercent: exam.MinVolumePercent, Locked: principal.Locked, NetworkLocksLeft: NetworkLocksLeft(principal.Session), RemoteTools: domain.DefaultRemoteTools()}
		return nil
	})
	if err != nil {
		return LoginResult{}, err
	}
	if decisionErr != nil {
		return LoginResult{}, decisionErr
	}
	return result, nil
}

// loginExam is the exam a student logs in to, the published one, and the student's name on the roster of its class. The PIN must
// be the exam's, compared in constant time, and the student must be on the roster: both are refused with the same error.
func loginExam(ctx context.Context, tx SessionTransaction, accountNumber, pin string) (domain.Exam, string, error) {
	examID, classID, err := tx.CurrentExam(ctx)
	if err != nil {
		return domain.Exam{}, "", err
	}
	if examID == "" {
		return domain.Exam{}, "", ErrNoCurrentExam
	}
	exam, err := tx.Exam(ctx, examID)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Exam{}, "", ErrNoCurrentExam
	}
	if err != nil {
		return domain.Exam{}, "", err
	}
	expected, provided := sha256.Sum256([]byte(exam.PIN)), sha256.Sum256([]byte(pin))
	if subtle.ConstantTimeCompare(expected[:], provided[:]) != 1 {
		return domain.Exam{}, "", ErrInvalidCredentials
	}
	studentName, err := tx.ClassStudentName(ctx, classID, accountNumber)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Exam{}, "", ErrInvalidCredentials
	}
	if err != nil {
		return domain.Exam{}, "", err
	}
	return exam, studentName, nil
}

// openSession is the student's session of the exam, and whether an earlier login opened it. The first login opens it, while the exam
// still admits students.
func openSession(ctx context.Context, tx SessionTransaction, exam domain.Exam, accountNumber string, now time.Time) (domain.Session, bool, error) {
	session, err := tx.SessionByAccount(ctx, accountNumber, exam.ID)
	if err == nil {
		return session, true, nil
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return domain.Session{}, false, err
	}
	session, err = newSession(ctx, tx, exam, accountNumber, now)
	return session, false, err
}

// newSession stores a new session of the exam for the student, unless the exam has ended or its admission window is closed.
func newSession(ctx context.Context, tx SessionTransaction, exam domain.Exam, accountNumber string, now time.Time) (domain.Session, error) {
	if exam.EndsAt != nil && !now.Before(*exam.EndsAt) {
		return domain.Session{}, ErrExamEnded
	}
	if (exam.OpensAt != nil && now.Before(*exam.OpensAt)) || (exam.ClosesAt != nil && !now.Before(*exam.ClosesAt)) {
		return domain.Session{}, ErrAdmissionClosed
	}
	duration, grace, err := examTiming(exam)
	if err != nil {
		return domain.Session{}, err
	}
	id, token, err := sessionCredentials()
	if err != nil {
		return domain.Session{}, err
	}
	// The session copies the settings the exam was published with: everything about it follows that copy.
	session := domain.Session{ID: id, AccountNumber: accountNumber, ExamID: exam.ID, Token: token,
		StartedAt: now, DeadlineAt: now.Add(duration), GraceUntil: now.Add(duration).Add(grace), Status: domain.Active, Policy: exam.Policy, EndsAt: exam.EndsAt}
	if err := tx.InsertSession(ctx, session); err != nil {
		return domain.Session{}, err
	}
	return session, nil
}

// resumption is how a login to a session an earlier login opened goes: refused, or accepted with the session's new token.
type resumption struct {
	// refused says the session is open on another computer; the refusal is already recorded.
	refused *SessionOpenError
	token   string
	// released says a proctor let this login in.
	released bool
}

// resumeSession decides a login to a session an earlier login opened. While another computer still has it open, the login is refused
// and the attempt recorded for the proctor, unless a proctor released the session. An accepted login gets a new token, which cuts off
// whatever still holds the old one.
func resumeSession(ctx context.Context, tx SessionTransaction, session domain.Session, now time.Time) (resumption, error) {
	gate, err := tx.LoginGate(ctx, session.ID)
	if err != nil {
		return resumption{}, err
	}
	released := gate.ReleasedAt != nil
	if open := sessionOpenFor(session, gate, now); open > 0 && !released {
		seconds := int64((open + time.Second - 1) / time.Second)
		refusal, err := json.Marshal(struct {
			RemoteAddr    string `json:"remote_addr"`
			RetryAfterSec int64  `json:"retry_after_s"`
		}{remoteAddrFrom(ctx), seconds})
		if err != nil {
			return resumption{}, err
		}
		if err := tx.AddEvent(ctx, domain.Event{SessionID: session.ID, Type: "login_refused", OccurredAt: now, Detail: refusal}); err != nil {
			return resumption{}, err
		}
		return resumption{refused: &SessionOpenError{Seconds: seconds}}, nil
	}
	token, err := newToken()
	if err != nil {
		return resumption{}, err
	}
	if err := tx.RotateToken(ctx, session.ID, token); err != nil {
		return resumption{}, err
	}
	return resumption{token: token, released: released}, nil
}

// recordLogin records an accepted login in the session's history: whether it resumed the session, and whether a proctor let it in.
func recordLogin(ctx context.Context, tx SessionTransaction, sessionID string, resumed, released bool, now time.Time) error {
	detail, err := json.Marshal(struct {
		Resumed  bool `json:"resumed"`
		Released bool `json:"released,omitempty"`
	}{Resumed: resumed, Released: released})
	if err != nil {
		return err
	}
	return tx.AddEvent(ctx, domain.Event{SessionID: sessionID, Type: "login", OccurredAt: now, Detail: detail})
}

func (s *Sessions) Authenticate(ctx context.Context, token string) (Principal, error) {
	if token == "" {
		return Principal{}, ErrInvalidToken
	}
	var principal Principal
	err := s.repository.WithSessionTransaction(ctx, func(tx SessionTransaction) error {
		now := s.clock.Now().UTC()
		session, err := tx.SessionByToken(ctx, token)
		if errors.Is(err, domain.ErrNotFound) {
			return ErrInvalidToken
		}
		if err != nil {
			return err
		}
		if principal, _, err = s.reconcileSession(ctx, tx, session, now); err != nil {
			return err
		}
		principal.Locked, err = lockInfoForStudent(ctx, tx, principal.Session)
		return err
	})
	if err != nil {
		return Principal{}, err
	}
	return principal, nil
}

func (s *Sessions) reconcileSession(ctx context.Context, tx SessionTransaction, session domain.Session, now time.Time) (Principal, bool, error) {
	lifecycle := domain.EvaluateSession(session, now)
	changed := false
	if session.Status == domain.Active && lifecycle.Status != domain.Active && !lifecycle.EndedByEndTime {
		var err error
		changed, err = tx.EnterGrace(ctx, session.ID)
		if err != nil {
			return Principal{}, false, err
		}
		if changed {
			detail, err := json.Marshal(struct {
				DeadlineAt time.Time `json:"deadline_at"`
			}{session.DeadlineAt})
			if err != nil {
				return Principal{}, false, err
			}
			if err := tx.AddEvent(ctx, domain.Event{SessionID: session.ID, Type: "grace_started", OccurredAt: now, Detail: detail}); err != nil {
				return Principal{}, false, err
			}
			session.Status = domain.Grace
		}
	}
	if lifecycle.FinalizationPending {
		var err error
		reason := "grace_expired"
		if lifecycle.EndedByEndTime {
			reason = "end_time_reached"
		}
		session, err = s.finalize(ctx, tx, session, now, nil, finalization{Status: domain.Submitted, Reason: reason})
		if err != nil {
			return Principal{}, false, err
		}
		lifecycle = domain.EvaluateSession(session, now)
	}
	var reason string
	if terminal(session) {
		event, err := tx.FinalizationEvent(ctx, session.ID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return Principal{}, false, err
		}
		if err == nil {
			var detail struct {
				Reason string `json:"reason"`
			}
			if err := json.Unmarshal(event.Detail, &detail); err != nil {
				return Principal{}, false, err
			}
			reason = detail.Reason
		}
	}
	return Principal{Policy: clientPolicy(session.Policy), Session: session, Lifecycle: lifecycle, ServerTime: now, Locked: lockInfo(session), NetworkLocksLeft: NetworkLocksLeft(session), FinalReason: reason}, changed, nil
}

func examTiming(exam domain.Exam) (time.Duration, time.Duration, error) {
	const maxSeconds = math.MaxInt64 / int64(time.Second)
	if exam.DurationSeconds <= 0 || exam.GraceSeconds <= 0 || exam.ExtraGraceSeconds < 0 || exam.DurationSeconds > maxSeconds || exam.GraceSeconds > maxSeconds-exam.DurationSeconds || exam.ExtraGraceSeconds > maxSeconds-exam.DurationSeconds-exam.GraceSeconds {
		return 0, 0, fmt.Errorf("invalid exam timing")
	}
	return time.Duration(exam.DurationSeconds) * time.Second, time.Duration(exam.GraceSeconds+exam.ExtraGraceSeconds) * time.Second, nil
}

func randomUUID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", fmt.Errorf("generate UUID: %w", err)
	}
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:]), nil
}

func sessionCredentials() (string, string, error) {
	id, err := randomUUID()
	if err != nil {
		return "", "", err
	}
	token, err := newToken()
	if err != nil {
		return "", "", err
	}
	return id, token, nil
}

// newToken is a session's secret: the credential its application sends with every request.
func newToken() (string, error) {
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", fmt.Errorf("generate session token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(token[:]), nil
}
