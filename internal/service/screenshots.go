package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png" // uploads may still be PNG
	"io"
	"os"
	"time"

	"exam-platform/internal/domain"
)

const MaxScreenshotBytes int64 = 16 << 20
const MaxScreenshotDimension = 16384
const MaxScreenshotPixels int64 = 40000000

// Stored screenshots are canonical JPEG of at most two 1080p screens' worth of pixels, the longer side at most 3840; the
// student application scales larger desktops down before uploading.
const (
	MaxStoredPixels      int64 = 2 * 1920 * 1080
	MaxStoredSide              = 3840
	storedJPEGQuality          = 80
	thumbnailJPEGQuality       = 70
)
const PendingScreenshotWindow = 60 * time.Second

var ErrScreenshotIneligible = errors.New("screenshot incident is not eligible")

type ScreenshotWait struct{ Seconds int64 }

func (e *ScreenshotWait) Error() string { return "screenshot threshold has not elapsed" }
func (e *ScreenshotWait) Unwrap() error { return ErrScreenshotIneligible }

var ErrScreenshotTooLarge = errors.New("screenshot exceeds image limits")
var ErrScreenshotsPurged = errors.New("screenshots for this exam were purged")
var ErrScreenshotUnavailable = errors.New("screenshot is unavailable")

type ScreenshotTransaction interface {
	SessionTransaction
	ScreenshotStoreID(context.Context) (string, error)
	FocusEvent(context.Context, string, int64) (domain.Event, error)
	FocusBoundary(context.Context, string, int64) (domain.Event, error)
	ScreenshotByCapture(context.Context, string, int64, int) (domain.Screenshot, error)
	SessionScreenshotCount(context.Context, string) (int, error)
	ScreenshotByID(context.Context, int64) (domain.Screenshot, error)
	ScreenshotRows(context.Context, string) ([]domain.Screenshot, error)
	InsertScreenshot(context.Context, domain.Screenshot) (int64, error)
	DeleteScreenshot(context.Context, int64) error
	ScreenshotsPurged(context.Context, string) (bool, error)
	MarkScreenshotPurge(context.Context, string, time.Time) error
	// DeletedFiles lists the paths of screenshot files whose exam was deleted and that are not known to be removed yet.
	DeletedFiles(context.Context) ([]string, error)
	// ForgetDeletedFile takes a path off that list once its file is gone.
	ForgetDeletedFile(context.Context, string) error
}
type ScreenshotRepository interface {
	WithScreenshotTransaction(context.Context, func(ScreenshotTransaction) error) error
}
type Screenshots struct {
	repository ScreenshotRepository
	sessions   *Sessions
	root       *os.Root
	gate       chan struct{}
}
type ScreenshotResult struct {
	domain.ScreenshotMetadata
	Duplicate bool `json:"duplicate"`
}
type PurgeResult struct {
	ExamID   string  `json:"exam_id"`
	Deleted  int     `json:"deleted"`
	Failed   []int64 `json:"failed_screenshot_ids"`
	Complete bool    `json:"complete"`
}

// NewScreenshots binds a dedicated private image root to this database; use one live instance per root.
func NewScreenshots(repository ScreenshotRepository, sessions *Sessions, directory string) (*Screenshots, error) {
	info, err := os.Lstat(directory)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("screenshot root must be a real directory")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	s := &Screenshots{repository: repository, sessions: sessions, root: root, gate: make(chan struct{}, 1)}
	if err := s.claimRoot(); err != nil {
		root.Close()
		return nil, err
	}
	return s, nil
}
func (s *Screenshots) Close() error { return s.root.Close() }
func (s *Screenshots) lock(ctx context.Context) error {
	select {
	case s.gate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (s *Screenshots) unlock() { <-s.gate }
func screenshotPath(session string, event int64, index int) string {
	return fmt.Sprintf("%s/%d-%d.jpg", session, event, index)
}

// eligible says whether capture index of a focus loss may be stored now: the loss must have lasted past the session's
// threshold, and past one more capture interval for each capture after the second (a client's clock and its event
// delivery can lag the server's by a little, so capture 1 only needs the threshold too).
func (s *Screenshots) eligible(ctx context.Context, tx ScreenshotTransaction, token string, eventID int64, index int, now time.Time) (domain.Session, error) {
	session, loss, err := captureLoss(ctx, tx, token, eventID, index)
	if err != nil {
		return session, err
	}
	if loss.Type == "locked" {
		return session, lockShotEligible(session, loss, now)
	}
	if loss.Type != "focus_lost" {
		return session, ErrScreenshotIneligible
	}
	if err := absenceAtLock(ctx, tx, session, eventID); err != nil {
		return session, err
	}
	if err := confirmedLoss(session, loss); err != nil {
		return session, err
	}
	effective := screenshotEnd(session)
	if pastScreenshotWindow(effective, now) {
		return session, ErrScreenshotIneligible
	}
	until, open, err := absenceEnd(ctx, tx, session, eventID, now, effective)
	if err != nil {
		return session, err
	}
	policy := session.Policy
	elapsed := domain.NonnegativeElapsed(until, loss.OccurredAt)
	required := policy.FocusThreshold + time.Duration(max(index-1, 0))*policy.CaptureInterval
	if elapsed <= required {
		if open && until.Equal(now) && now.Before(effective) {
			return session, &ScreenshotWait{Seconds: int64((required-elapsed)/time.Second) + 1}
		}
		return session, ErrScreenshotIneligible
	}
	return session, nil
}

// captureLoss is the session of token and its event eventID. A capture past the per-absence limit, or of an exam whose
// screenshots were purged, is refused before the event is read.
func captureLoss(ctx context.Context, tx ScreenshotTransaction, token string, eventID int64, index int) (domain.Session, domain.Event, error) {
	session, err := tx.SessionByToken(ctx, token)
	if errors.Is(err, domain.ErrNotFound) {
		return session, domain.Event{}, ErrInvalidToken
	}
	if err != nil {
		return session, domain.Event{}, err
	}
	if index >= session.Policy.IncidentCaptures {
		return session, domain.Event{}, ErrScreenshotIneligible
	}
	purged, err := tx.ScreenshotsPurged(ctx, session.ExamID)
	if err != nil {
		return session, domain.Event{}, err
	}
	if purged {
		return session, domain.Event{}, ErrScreenshotsPurged
	}
	loss, err := tx.FocusEvent(ctx, session.ID, eventID)
	return session, loss, err
}

// absenceAtLock refuses a capture of a locked session unless it is of the absence the student was in when the exam locked.
// The screenshots stop at the lock: only the pending uploads of that absence are still accepted, and only the captures
// that were due before the lock (the lock ends the absence, absenceEnd).
func absenceAtLock(ctx context.Context, tx ScreenshotTransaction, session domain.Session, eventID int64) error {
	if session.LockedAt == nil {
		return nil
	}
	atLock, err := tx.FocusEventAtLock(ctx, session.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return ErrScreenshotIneligible
	}
	if err != nil {
		return err
	}
	if atLock.ID != eventID {
		return ErrScreenshotIneligible
	}
	return nil
}

// confirmedLoss refuses a capture of a loss reported while the connection was not confirmed, or of a session the server
// has never heard from.
func confirmedLoss(session domain.Session, loss domain.Event) error {
	var detail struct {
		Unconfirmed bool `json:"connection_unconfirmed"`
	}
	if err := json.Unmarshal(loss.Detail, &detail); err != nil {
		return err
	}
	if detail.Unconfirmed || session.LastSeen == nil {
		return ErrScreenshotIneligible
	}
	return nil
}

// absenceEnd is until when the absence of the loss eventID counts: now, or else the earliest of the end of the screenshots
// (effective), the event that ended the absence, the loss of contact after the last heartbeat, and the lock. open says no
// event has ended the absence yet.
func absenceEnd(ctx context.Context, tx ScreenshotTransaction, session domain.Session, eventID int64, now, effective time.Time) (until time.Time, open bool, err error) {
	until = now
	if until.After(effective) {
		until = effective
	}
	boundary, err := tx.FocusBoundary(ctx, session.ID, eventID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return until, false, err
	}
	open = err != nil
	if !open {
		end, err := boundaryTime(boundary)
		if err != nil {
			return until, false, err
		}
		if end.Before(until) {
			until = end
		}
	}
	gap := session.LastSeen.Add(session.Policy.OverdueThreshold)
	if gap.Before(until) {
		until = gap
	}
	if session.LockedAt != nil && session.LockedAt.Before(until) {
		until = *session.LockedAt
	}
	return until, open, nil
}

// boundaryTime is when the event that ended an absence ended it: when it happened, or for a network gap when contact was
// lost, if that was earlier.
func boundaryTime(boundary domain.Event) (time.Time, error) {
	end := boundary.OccurredAt
	if boundary.Type != "network_gap" {
		return end, nil
	}
	var d struct {
		Since time.Time `json:"overdue_after"`
	}
	if err := json.Unmarshal(boundary.Detail, &d); err != nil {
		return end, err
	}
	if !d.Since.IsZero() && d.Since.Before(end) {
		end = d.Since
	}
	return end, nil
}

// lockShotEligible says whether a screenshot may be stored under the record of a lock. Only the locks for the network have
// any, the one a student asked for to change network and the one for lack of contact, since the student application gives the
// student the run of the computer during them to reconnect. It takes the screenshots while the exam is locked, even with the
// server out of reach, and sends them once the server has recorded the lock, so nothing about when they were taken can be
// checked here; and whether the server or the application made the lock does not matter, since the application may only
// learn of a lock the server made once it is back in touch. What bounds them is the lock itself, the counts of the policy (the
// caller checks the per-lock one, and the per-student one comes after) and the end of the exam.
func lockShotEligible(session domain.Session, lock domain.Event, now time.Time) error {
	var detail struct {
		Reason string `json:"reason"`
	}
	if json.Unmarshal(lock.Detail, &detail) != nil || !lockWatchedByScreenshots(detail.Reason) {
		return ErrScreenshotIneligible
	}
	if pastScreenshotWindow(screenshotEnd(session), now) {
		return ErrScreenshotIneligible
	}
	return nil
}

// screenshotEnd is when the exam ended as far as its screenshots go: the end of its time, or its submission when that came first.
func screenshotEnd(session domain.Session) time.Time {
	_, effective := session.EffectiveTimes()
	if session.SubmittedAt != nil && session.SubmittedAt.Before(effective) {
		effective = *session.SubmittedAt
	}
	return effective
}

// pastScreenshotWindow says whether it is too late for a screenshot to be stored: the ones taken before the end of the exam may
// still arrive for PendingScreenshotWindow after it.
func pastScreenshotWindow(end, now time.Time) bool {
	return now.After(end.Add(PendingScreenshotWindow))
}

// readScreenshot reads an uploaded or stored PNG or JPEG within the dimension limits.
func readScreenshot(input io.Reader) ([]byte, image.Image, error) {
	data, err := io.ReadAll(io.LimitReader(input, MaxScreenshotBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) > MaxScreenshotBytes {
		return nil, nil, ErrScreenshotTooLarge
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "png" && format != "jpeg" {
		return nil, nil, ErrInvalidInput
	}
	if config.Width < 1 || config.Height < 1 || config.Width > MaxScreenshotDimension || config.Height > MaxScreenshotDimension || int64(config.Width)*int64(config.Height) > MaxScreenshotPixels {
		return nil, nil, ErrScreenshotTooLarge
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, nil, ErrInvalidInput
	}
	return data, img, nil
}

// storable says whether an image is small enough to keep as it is; larger desktops are scaled down by the client.
func storable(img image.Image) bool {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	return int64(w)*int64(h) <= MaxStoredPixels && max(w, h) <= MaxStoredSide
}

// Upload stores capture index of the focus loss eventID. A capture past the incident or session limit is ineligible.
func (s *Screenshots) Upload(ctx context.Context, token string, eventID int64, index int, clientAt *time.Time, input io.Reader) (ScreenshotResult, error) {
	clientAt, err := captureTime(eventID, index, clientAt)
	if err != nil {
		return ScreenshotResult{}, err
	}
	if err := s.lock(ctx); err != nil {
		return ScreenshotResult{}, err
	}
	defer s.unlock()
	session, existing, err := s.capture(ctx, token, eventID, index)
	if err != nil {
		return ScreenshotResult{}, err
	}
	_, img, err := readScreenshot(input)
	if err != nil {
		return ScreenshotResult{}, err
	}
	if !storable(img) {
		return ScreenshotResult{}, ErrScreenshotTooLarge
	}
	if existing.ID != 0 {
		return s.duplicate(existing)
	}
	if err := ctx.Err(); err != nil {
		return ScreenshotResult{}, err
	}
	record, data, err := canonicalScreenshot(session, eventID, index, clientAt, img)
	if err != nil {
		return ScreenshotResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return ScreenshotResult{}, err
	}
	if err := s.writeAtomic(record, data); err != nil {
		return ScreenshotResult{}, err
	}
	if err := s.insert(ctx, token, &record); err != nil {
		s.removeUncommitted(record)
		return ScreenshotResult{}, err
	}
	return ScreenshotResult{record.ScreenshotMetadata, false}, nil
}

// captureTime refuses an upload that cannot name a capture, and gives the time the client says it captured the screen in
// UTC; a time that cannot be written as text is refused.
func captureTime(eventID int64, index int, clientAt *time.Time) (*time.Time, error) {
	if eventID <= 0 || index < 0 {
		return nil, ErrInvalidInput
	}
	if clientAt == nil {
		return nil, nil
	}
	at := clientAt.UTC()
	if _, err := at.MarshalText(); err != nil {
		return nil, ErrInvalidInput
	}
	return &at, nil
}

// capture is the session of token, which may store capture index of eventID now, and the screenshot already stored for that
// capture (ID 0 when there is none). A new capture past the session's limit is refused.
func (s *Screenshots) capture(ctx context.Context, token string, eventID int64, index int) (domain.Session, domain.Screenshot, error) {
	var session domain.Session
	var existing domain.Screenshot
	err := s.repository.WithScreenshotTransaction(ctx, func(tx ScreenshotTransaction) error {
		var err error
		session, err = s.eligible(ctx, tx, token, eventID, index, s.sessions.clock.Now().UTC())
		if err != nil {
			return err
		}
		existing, err = tx.ScreenshotByCapture(ctx, session.ID, eventID, index)
		if errors.Is(err, domain.ErrNotFound) {
			count, err := tx.SessionScreenshotCount(ctx, session.ID)
			if err != nil {
				return err
			}
			if count >= session.Policy.SessionCaptures {
				return ErrScreenshotIneligible
			}
			return nil
		}
		return err
	})
	return session, existing, err
}

// duplicate answers the retry of a capture already stored: the screenshot is reported again while it is whole, and as
// purged while it is being deleted.
func (s *Screenshots) duplicate(existing domain.Screenshot) (ScreenshotResult, error) {
	if existing.State != "ready" {
		return ScreenshotResult{}, ErrScreenshotsPurged
	}
	if _, err := s.read(existing); err != nil {
		return ScreenshotResult{}, err
	}
	return ScreenshotResult{existing.ScreenshotMetadata, true}, nil
}

// canonicalScreenshot is the JPEG that is stored for img, and the record of it. Re-encoding keeps only the pixels: no
// metadata the client put in the file is stored.
func canonicalScreenshot(session domain.Session, eventID int64, index int, clientAt *time.Time, img image.Image) (domain.Screenshot, []byte, error) {
	var canonical bytes.Buffer
	if err := jpeg.Encode(&canonical, img, &jpeg.Options{Quality: storedJPEGQuality}); err != nil {
		return domain.Screenshot{}, nil, err
	}
	if int64(canonical.Len()) > MaxScreenshotBytes {
		return domain.Screenshot{}, nil, ErrScreenshotTooLarge
	}
	sum := sha256.Sum256(canonical.Bytes())
	record := domain.Screenshot{SessionID: session.ID, ExamID: session.ExamID, Path: screenshotPath(session.ID, eventID, index), SHA256: hex.EncodeToString(sum[:]), State: "ready", ScreenshotMetadata: domain.ScreenshotMetadata{EventLogID: eventID, CaptureIndex: index, ContentType: "image/jpeg", ScreenshotInfo: domain.ScreenshotInfo{Width: img.Bounds().Dx(), Height: img.Bounds().Dy(), Bytes: int64(canonical.Len()), ClientCapturedAt: clientAt}}}
	return record, canonical.Bytes(), nil
}

// insert stores the row of record once its file is written, after checking again that the capture is eligible now; record
// gets the row's ID and the time it was stored.
func (s *Screenshots) insert(ctx context.Context, token string, record *domain.Screenshot) error {
	return s.repository.WithScreenshotTransaction(ctx, func(tx ScreenshotTransaction) error {
		now := s.sessions.clock.Now().UTC()
		if _, err := s.eligible(ctx, tx, token, record.EventLogID, record.CaptureIndex, now); err != nil {
			return err
		}
		record.CapturedAt = now
		id, err := tx.InsertScreenshot(ctx, *record)
		record.ID = id
		return err
	})
}

// removeUncommitted removes the file of record after its row failed to commit. A failed commit can be ambiguous, so the file
// is removed only after proving no row committed.
func (s *Screenshots) removeUncommitted(record domain.Screenshot) {
	check, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var found bool
	lookup := s.repository.WithScreenshotTransaction(check, func(tx ScreenshotTransaction) error {
		_, e := tx.ScreenshotByCapture(check, record.SessionID, record.EventLogID, record.CaptureIndex)
		found = e == nil
		if errors.Is(e, domain.ErrNotFound) {
			return nil
		}
		return e
	})
	if lookup == nil && !found {
		_ = s.remove(record.Path)
	}
}

// Get returns a stored screenshot, or a JPEG thumbnail of it, with its content type.
func (s *Screenshots) Get(ctx context.Context, id int64, thumbnail bool) ([]byte, string, error) {
	if id <= 0 {
		return nil, "", ErrInvalidInput
	}
	if err := s.lock(ctx); err != nil {
		return nil, "", err
	}
	defer s.unlock()
	var record domain.Screenshot
	err := s.repository.WithScreenshotTransaction(ctx, func(tx ScreenshotTransaction) error {
		var e error
		record, e = tx.ScreenshotByID(ctx, id)
		if e != nil {
			return e
		}
		purged, e := tx.ScreenshotsPurged(ctx, record.ExamID)
		if purged {
			return domain.ErrNotFound
		}
		return e
	})
	if err != nil {
		return nil, "", err
	}
	if record.State != "ready" {
		return nil, "", domain.ErrNotFound
	}
	data, err := s.read(record)
	if err != nil {
		return nil, "", err
	}
	if !thumbnail {
		return data, record.ContentType, nil
	}
	_, img, err := readScreenshot(bytes.NewReader(data))
	if err != nil {
		return nil, "", err
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	scale := max(float64(w)/640, float64(h)/480, 1)
	tw, th := max(1, int(float64(w)/scale)), max(1, int(float64(h)/scale))
	out := image.NewRGBA(image.Rect(0, 0, tw, th))
	for y := 0; y < th; y++ {
		for x := 0; x < tw; x++ {
			out.Set(x, y, img.At(img.Bounds().Min.X+x*w/tw, img.Bounds().Min.Y+y*h/th))
		}
	}
	var b bytes.Buffer
	err = jpeg.Encode(&b, out, &jpeg.Options{Quality: thumbnailJPEGQuality})
	return b.Bytes(), "image/jpeg", err
}
func (s *Screenshots) Purge(ctx context.Context, exam string) (PurgeResult, error) {
	result := PurgeResult{ExamID: exam, Failed: []int64{}}
	if !validProctorID(exam) {
		return result, ErrInvalidInput
	}
	if err := s.lock(ctx); err != nil {
		return result, err
	}
	defer s.unlock()
	var rows []domain.Screenshot
	err := s.repository.WithScreenshotTransaction(ctx, func(tx ScreenshotTransaction) error {
		if _, err := tx.Exam(ctx, exam); err != nil {
			return err
		}
		if err := tx.MarkScreenshotPurge(ctx, exam, s.sessions.clock.Now().UTC()); err != nil {
			return err
		}
		var err error
		rows, err = tx.ScreenshotRows(ctx, exam)
		return err
	})
	if err != nil {
		return result, err
	}
	for _, record := range rows {
		if err := s.delete(ctx, record); err != nil {
			result.Failed = append(result.Failed, record.ID)
		} else {
			result.Deleted++
		}
	}
	result.Complete = len(result.Failed) == 0
	return result, nil
}
