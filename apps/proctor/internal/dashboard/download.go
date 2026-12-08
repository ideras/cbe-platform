package dashboard

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"exam-platform/shared/examdoc"
)

// Downloading the students' submissions after an exam: one Markdown file per finished student, in a folder named after the
// class and the exam, with an _index.md acting as a grading checklist. The exam is the one imported into the class; its
// Markdown source is stored on the server so each file is the exam itself with the student's answers filled in. For an exam
// without a stored source the answers are listed under their slot IDs instead.
//
// A download has one of two formats. The complete one is the above. The answers-only one writes each student's saved answers
// under the exam's field IDs and labels without the exam's questions, so a student can be given their own responses, or a grader
// can read compact files next to one shared exam, rubric and solution; it never needs the exam's Markdown.

const (
	// FormatComplete is the exam with each student's answers filled in. It is the default and what DownloadSubmissions writes.
	FormatComplete = "complete"
	// FormatAnswersOnly is each student's saved answers and field labels, without the exam's questions.
	FormatAnswersOnly = "answers-only"
)

// answersOnlySchema is the version of the answers-only files' front matter, written as export_schema.
const answersOnlySchema = 1

// indexFileName is the checklist written next to the students' files.
const indexFileName = "_index.md"

// DownloadPreview is what the download dialog shows before the proctor chooses a folder.
type DownloadPreview struct {
	ExamID    string `json:"exam_id"`
	Title     string `json:"title"`
	ClassName string `json:"class_name"`
	// FolderName is the folder name offered in the dialog for a complete download. The proctor may change it before downloading.
	FolderName string `json:"folder_name"`
	// AnswersOnlyFolderName is the one offered for an answers-only download: the same name with -AnswersOnly, so the two formats
	// do not land in the same folder by default.
	AnswersOnlyFolderName string `json:"answers_only_folder_name"`
	// Finished sessions are downloaded; Working and Finishing ones are skipped; NeverLoggedIn ones appear only in _index.md.
	Finished      int `json:"finished"`
	Working       int `json:"working"`
	Finishing     int `json:"finishing"`
	NeverLoggedIn int `json:"never_logged_in"`
	// SourceAvailable says whether the exam's Markdown is on the server. Without it a complete download lists only the answers; an
	// answers-only download never uses the Markdown.
	SourceAvailable bool `json:"source_available"`
}

// DownloadSkipped names a student whose session is not finished, so no file was written for them.
type DownloadSkipped struct {
	StudentName   string `json:"student_name"`
	AccountNumber string `json:"account_number"`
	// Status is "working" or "finishing" (the student's time is over but the server has not finalized the session).
	Status string `json:"status"`
}

// DownloadFailure names a student whose file could not be fetched, rendered or written.
type DownloadFailure struct {
	StudentName   string `json:"student_name"`
	AccountNumber string `json:"account_number"`
	Error         string `json:"error"`
}

// DownloadProgress is read while a download runs, so the dialog can show how many students have been processed.
type DownloadProgress struct {
	Running bool   `json:"running"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Current string `json:"current,omitempty"`
}

// DownloadResult is what one download did. NeedsConfirmation is true when the folder already exists and replace was false:
// the page then asks before replacing the files the earlier download wrote.
type DownloadResult struct {
	NeedsConfirmation bool   `json:"needs_confirmation"`
	Folder            string `json:"folder"`
	FolderName        string `json:"folder_name"`
	// Format is the format that was asked for: FormatComplete or FormatAnswersOnly.
	Format string `json:"format"`
	// ExistingFormat is, when the folder exists, the format its _index.md says it holds: an index without a format is a complete
	// download from before the formats existed. It is empty when the folder has no readable _index.md.
	ExistingFormat string            `json:"existing_format"`
	ReplaceCount   int               `json:"replace_count"`
	Files          []string          `json:"files"`
	Skipped        []DownloadSkipped `json:"skipped"`
	Failed         []DownloadFailure `json:"failed"`
	Warnings       []string          `json:"warnings"`
}

type examDetail struct {
	EndsAt         *time.Time      `json:"ends_at"`
	ExamID         string          `json:"exam_id"`
	Title          string          `json:"title"`
	ClassID        string          `json:"class_id"`
	ClassName      string          `json:"class_name"`
	Navigation     string          `json:"navigation"`
	Content        examdoc.Content `json:"content"`
	SourceMarkdown *string         `json:"source_markdown"`
}

type submissionVersion struct {
	VersionID int64             `json:"version_id"`
	Sequence  int64             `json:"version_seq"`
	SavedAt   time.Time         `json:"saved_at"`
	Answers   map[string]string `json:"answers"`
}

type submission struct {
	SessionID      string             `json:"session_id"`
	ExamID         string             `json:"exam_id"`
	AccountNumber  string             `json:"account_number"`
	StudentName    string             `json:"student_name"`
	Status         string             `json:"status"`
	Final          bool               `json:"final"`
	Reason         string             `json:"reason"`
	OperatorReason string             `json:"operator_reason"`
	SubmittedAt    *time.Time         `json:"submitted_at"`
	Version        *submissionVersion `json:"version"`
}

// PrepareDownload reads the exam and its sessions and counts who will be downloaded, storing nothing.
func (s *Service) PrepareDownload(examID string) (DownloadPreview, error) {
	examID = strings.TrimSpace(examID)
	if !validID(examID) {
		return DownloadPreview{}, errors.New("Invalid exam selection.")
	}
	ctx, base, token, _, err := s.adminConnection()
	if err != nil {
		return DownloadPreview{}, err
	}
	detail, roster, err := readDownloadInputs(ctx, s, base, token, examID)
	if err != nil {
		return DownloadPreview{}, err
	}
	preview := DownloadPreview{ExamID: detail.ExamID, Title: detail.Title, ClassName: detail.ClassName,
		FolderName: downloadFolderName(detail.ClassName, detail.Title), AnswersOnlyFolderName: answersOnlyFolderName(detail.ClassName, detail.Title),
		NeverLoggedIn: len(roster.Missing), SourceAvailable: detail.SourceMarkdown != nil}
	for _, session := range roster.Sessions {
		switch {
		case session.Final != nil:
			preview.Finished++
		case unfinishedState(session) == "finishing":
			preview.Finishing++
		default:
			preview.Working++
		}
	}
	return preview, nil
}

// ChooseDownloadFolder asks the proctor for the parent folder of the next download and remembers it, so the page never names
// a path itself. An empty path means the dialog was cancelled. It stores nothing else and starts no download.
func (s *Service) ChooseDownloadFolder() (string, error) {
	s.mu.Lock()
	busy, previous := s.view.Busy, s.downloadParent
	s.mu.Unlock()
	if busy {
		return "", errors.New("Wait for the current action to finish.")
	}
	path, err := s.chooseFolder(FolderDialog{Title: "Choose where to create the output folder", Directory: previous})
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", nil
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", errors.New("The chosen folder is not usable.")
	}
	info, err := os.Stat(absolute)
	if err != nil || !info.IsDir() {
		return "", errors.New("Choose an existing folder.")
	}
	s.mu.Lock()
	s.downloadParent = absolute
	s.mu.Unlock()
	return absolute, nil
}

// DownloadProgress reports how far the running download has got. It stays available after the download finishes, with
// Running false and Done equal to Total.
func (s *Service) DownloadProgress() DownloadProgress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.downloadProgress
}

func (s *Service) setDownloadProgress(progress DownloadProgress) {
	s.mu.Lock()
	s.downloadProgress = progress
	s.mu.Unlock()
}

// DownloadSubmissions writes one complete Markdown file per finished student (the exam with their answers filled in), plus
// _index.md, in the folder folderName inside the parent folder chosen with ChooseDownloadFolder. It is
// DownloadSubmissionsWithMode with FormatComplete, kept for callers from before the formats existed.
func (s *Service) DownloadSubmissions(examID, folderName string, replace, confirmed bool) (DownloadResult, error) {
	return s.DownloadSubmissionsWithMode(examID, folderName, FormatComplete, replace, confirmed)
}

// DownloadSubmissionsWithMode writes one Markdown file per finished student, plus _index.md, in the folder folderName inside the
// parent folder chosen with ChooseDownloadFolder. mode is FormatComplete (the exam with the answers filled in) or
// FormatAnswersOnly (the saved answers under their field labels, without the questions); any other value is refused before the
// server is asked anything. It refuses to replace an existing folder until replace is true, because the instructor may have
// written grading notes in those files; it never deletes a file it did not write. Progress is reported through
// DownloadProgress while it runs.
func (s *Service) DownloadSubmissionsWithMode(examID, folderName, mode string, replace, confirmed bool) (DownloadResult, error) {
	examID, folderName = strings.TrimSpace(examID), strings.TrimSpace(folderName)
	if err := downloadRequestProblem(examID, folderName, mode, confirmed); err != nil {
		return DownloadResult{}, err
	}
	parent, err := s.listedDownloadParent(examID)
	if err != nil {
		return DownloadResult{}, err
	}
	ctx, base, token, err := s.beginAdmin()
	if err != nil {
		return DownloadResult{}, err
	}
	defer s.endAction()
	// A poll may reach the service before the slower server reads finish; say a download is preparing instead of showing the
	// previous download's completed progress.
	s.setDownloadProgress(DownloadProgress{Running: true})
	started := false
	defer func() {
		if !started {
			s.setDownloadProgress(DownloadProgress{})
		}
	}()
	detail, roster, err := readDownloadInputs(ctx, s, base, token, examID)
	if err != nil {
		return DownloadResult{}, err
	}
	names := studentFileNames(downloadStudents(roster))
	folder := filepath.Join(parent, folderName)
	existing, exists, err := existingDownloadFiles(folder, names)
	if err != nil {
		return DownloadResult{}, err
	}
	if exists && !replace {
		return DownloadResult{NeedsConfirmation: true, Folder: folder, FolderName: folderName, Format: mode, ExistingFormat: existingExportFormat(folder), ReplaceCount: len(existing)}, nil
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return DownloadResult{}, errors.New("Cannot create the download folder.")
	}
	started = true
	run := &submissionDownload{s: s, ctx: ctx, base: base, token: token, examID: examID, mode: mode, detail: detail, roster: roster, names: names, folder: folder,
		total: finishedCount(roster), outcomes: map[string]exportOutcome{},
		result: DownloadResult{Folder: folder, FolderName: folderName, Format: mode, Files: []string{}, Skipped: []DownloadSkipped{}, Failed: []DownloadFailure{}, Warnings: []string{}}}
	s.setDownloadProgress(DownloadProgress{Running: true, Total: run.total})
	defer func() { s.setDownloadProgress(DownloadProgress{Total: run.total, Done: run.done}) }()
	run.now = time.Now()
	run.writeStudents()
	run.writeIndex()
	return run.result, nil
}

// downloadRequestProblem refuses a download whose format, confirmation, exam or folder name is wrong, before the server is
// asked anything.
func downloadRequestProblem(examID, folderName, mode string, confirmed bool) error {
	if mode != FormatComplete && mode != FormatAnswersOnly {
		return errors.New("Unknown download format; nothing was sent.")
	}
	if !confirmed {
		return errors.New("Explicit confirmation is required; nothing was sent.")
	}
	if !validID(examID) {
		return errors.New("Invalid exam selection; nothing was sent.")
	}
	if problem := downloadFolderProblem(folderName); problem != "" {
		return errors.New(problem)
	}
	return nil
}

// listedDownloadParent is the parent folder chosen with ChooseDownloadFolder, once the exam is known to be on the server's
// list.
func (s *Service) listedDownloadParent(examID string) (string, error) {
	s.mu.Lock()
	listed := false
	for _, exam := range s.view.Catalog.Exams {
		listed = listed || exam.ID == examID
	}
	parent := s.downloadParent
	s.mu.Unlock()
	if !listed {
		return "", errors.New("That exam is not on the server's list; nothing was sent. Look at the exam list again.")
	}
	if parent == "" {
		return "", errors.New("Choose a folder for the download first.")
	}
	return parent, nil
}

// finishedCount is how many students have a file to download: those whose session is final.
func finishedCount(roster Roster) int {
	total := 0
	for _, session := range roster.Sessions {
		if session.Final != nil {
			total++
		}
	}
	return total
}

// submissionDownload is one run of DownloadSubmissionsWithMode once its folder exists: what it read from the server, and what
// it has written so far.
type submissionDownload struct {
	s            *Service
	ctx          context.Context
	base, token  string
	examID, mode string
	detail       examDetail
	roster       Roster
	names        map[string]string
	folder       string
	now          time.Time
	total, done  int
	result       DownloadResult
	// fellBack is set once the result warns that the stored Markdown no longer matches; the warning is given once.
	fellBack bool
	// outcomes is what happened to each finished student's file in this run, by account number: the answers-only index lists
	// only files it wrote, and names the fields that need the instructor's attention.
	outcomes map[string]exportOutcome
}

// writeStudents writes the file of every finished student, lists the others as skipped, and makes the folder the one Open
// folder opens once it holds a student's file.
func (d *submissionDownload) writeStudents() {
	for _, session := range d.roster.Sessions {
		if session.Final == nil {
			d.result.Skipped = append(d.result.Skipped, DownloadSkipped{StudentName: session.Name, AccountNumber: session.Account, Status: unfinishedState(session)})
			continue
		}
		d.s.setDownloadProgress(DownloadProgress{Running: true, Total: d.total, Done: d.done, Current: session.Name})
		if message := d.writeStudent(session); message != "" {
			d.result.Failed = append(d.result.Failed, DownloadFailure{StudentName: session.Name, AccountNumber: session.Account, Error: message})
			d.outcomes[session.Account] = exportOutcome{failure: message}
		}
		d.done++
	}
	// Open folder is for the folder that holds students' files. A download that wrote none (nobody finished, or every one
	// failed) leaves the folder of the earlier download in place.
	if len(d.result.Files) > 0 {
		d.s.mu.Lock()
		d.s.downloadFolder = d.folder
		d.s.mu.Unlock()
	}
}

// writeStudent fetches, renders and writes one finished student's file. It returns why the file was not written, or "".
func (d *submissionDownload) writeStudent(session Session) string {
	sub, err := readSubmission(d.ctx, d.s, d.base, d.token, session.ID)
	if err != nil {
		return err.Error()
	}
	if sub.SessionID != session.ID || sub.ExamID != d.examID || !sub.Final || sub.SubmittedAt == nil || sub.Version == nil {
		return "The server's submission is incomplete."
	}
	name := d.names[sub.AccountNumber]
	if name == "" {
		name = normalizeFileName(sub.StudentName, sub.AccountNumber) + ".md"
	}
	data, fieldWarnings, err := d.render(sub, session.Locks)
	if err != nil {
		return err.Error()
	}
	if err := writePrivateFile(filepath.Join(d.folder, name), data); err != nil {
		return "Cannot write the file."
	}
	d.outcomes[session.Account] = exportOutcome{written: true, warnings: fieldWarnings}
	d.result.Files = append(d.result.Files, name)
	return ""
}

// render is a student's file in the download's format. A complete file that had to leave the questions out warns once.
func (d *submissionDownload) render(sub submission, locks []LockRecord) ([]byte, []examdoc.AnswersOnlyWarning, error) {
	if d.mode == FormatAnswersOnly {
		return renderAnswersOnly(d.detail, sub, d.now)
	}
	data, reason, err := renderSubmission(d.detail, sub, locks, d.now)
	if err == nil && reason != "" && !d.fellBack {
		d.fellBack = true
		d.result.Warnings = append(d.result.Warnings, fmt.Sprintf("This exam's stored Markdown no longer matches its stored answers (%s); its files list the answers without the questions.", reason))
	}
	return data, nil, err
}

// writeIndex writes _index.md in the download's format; failing to is reported as a failed file.
func (d *submissionDownload) writeIndex() {
	var index []byte
	var err error
	if d.mode == FormatAnswersOnly {
		d.result.Warnings = append(d.result.Warnings, answersOnlyWarnings(d.roster, d.outcomes)...)
		index, err = renderAnswersOnlyIndex(d.detail, d.roster, d.names, d.outcomes, d.now)
	} else {
		index, err = renderIndex(d.detail, d.roster, d.names, d.now)
	}
	if err != nil {
		d.result.Failed = append(d.result.Failed, DownloadFailure{StudentName: indexFileName, Error: err.Error()})
	} else if err := writePrivateFile(filepath.Join(d.folder, indexFileName), index); err != nil {
		d.result.Failed = append(d.result.Failed, DownloadFailure{StudentName: indexFileName, Error: "Cannot write the file."})
	}
}

// downloadFolderProblem says what is wrong with a proctor-chosen output folder name, or "" when it is a safe single path
// segment. The name is used as typed; only names that escapes the chosen parent or that a file system refuses are rejected.
func downloadFolderProblem(name string) string {
	switch {
	case name == "":
		return "Enter a name for the output folder."
	case name == "." || name == "..":
		return "The output folder name must be a real name, not . or .."
	case len(name) > 255:
		return "The output folder name must be at most 255 bytes."
	case !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl):
		return "The output folder name must be plain text."
	case strings.ContainsAny(name, `/\:*?"<>|`):
		return `The output folder name cannot contain / \ : * ? " < > or |.`
	case strings.HasSuffix(name, ".") || strings.HasSuffix(name, " "):
		return "The output folder name cannot end with a dot or a space."
	}
	base := name
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	upper := strings.ToUpper(base)
	switch upper {
	case "CON", "PRN", "AUX", "NUL":
		return "That name is reserved by Windows; choose another one."
	}
	if len(upper) == 4 && (strings.HasPrefix(upper, "COM") || strings.HasPrefix(upper, "LPT")) && upper[3] >= '1' && upper[3] <= '9' {
		return "That name is reserved by Windows; choose another one."
	}
	return ""
}

// OpenDownloadFolder opens the folder of the last download in the system's file manager. It takes no path from the page, so
// the page cannot make the dashboard open arbitrary folders, and it needs no server connection.
func (s *Service) OpenDownloadFolder() error {
	s.mu.Lock()
	folder := s.downloadFolder
	stopped := s.stopped
	s.mu.Unlock()
	if stopped {
		return errors.New("Dashboard is closing.")
	}
	if folder == "" {
		return errors.New("No submissions have been downloaded in this run of the dashboard.")
	}
	info, err := os.Stat(folder)
	if err != nil || !info.IsDir() {
		return errors.New("The download folder is no longer there.")
	}
	if s.opts.OpenFolder == nil {
		return errors.New("Opening a folder is not available in this build.")
	}
	if err := s.opts.OpenFolder(folder); err != nil {
		return errors.New("The download folder could not be opened.")
	}
	return nil
}

// chooseFolder opens the native folder dialog once at a time; an empty path means cancelled.
func (s *Service) chooseFolder(dialog FolderDialog) (string, error) {
	if s.opts.ChooseFolder == nil {
		return "", errors.New("Choosing a folder is not available in this build.")
	}
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return "", errors.New("Dashboard is closing.")
	}
	if s.picking {
		s.mu.Unlock()
		return "", errors.New("A file dialog is already open.")
	}
	s.picking = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.picking = false; s.mu.Unlock() }()
	path, err := s.opts.ChooseFolder(dialog)
	if err != nil {
		return "", errors.New("The folder dialog failed.")
	}
	return path, nil
}

func readDownloadInputs(ctx context.Context, s *Service, base, token, examID string) (examDetail, Roster, error) {
	var detail examDetail
	if err := getJSON(ctx, s.client, base, token, "GET", "/admin/exam/"+examID, nil, &detail); err != nil {
		return examDetail{}, Roster{}, err
	}
	var roster Roster
	if err := getJSON(ctx, s.client, base, token, "GET", "/admin/sessions?exam_id="+examID, nil, &roster); err != nil {
		return examDetail{}, Roster{}, err
	}
	if detail.ExamID != examID || strings.TrimSpace(detail.Title) == "" || strings.TrimSpace(detail.ClassName) == "" || roster.ExamID != examID {
		return examDetail{}, Roster{}, errors.New("The server's answer was invalid. Look at the exam list and try again.")
	}
	return detail, roster, nil
}

func readSubmission(ctx context.Context, s *Service, base, token, sessionID string) (submission, error) {
	var sub submission
	if err := getJSON(ctx, s.client, base, token, "GET", "/admin/session/"+sessionID+"/submission", nil, &sub); err != nil {
		return submission{}, err
	}
	return sub, nil
}

// unfinishedState says how a session that is not final is reported.
func unfinishedState(session Session) string {
	if session.FinalizationPending || session.Status == "grace" {
		return "finishing"
	}
	return "working"
}

// downloadStudents is every student of the class plus anyone with a session who has since left it, without duplicates.
func downloadStudents(roster Roster) []downloadStudent {
	seen := map[string]bool{}
	students := make([]downloadStudent, 0, len(roster.Sessions)+len(roster.Missing))
	for _, session := range roster.Sessions {
		if seen[session.Account] {
			continue
		}
		seen[session.Account] = true
		students = append(students, downloadStudent{Account: session.Account, Name: session.Name})
	}
	for _, student := range roster.Missing {
		if seen[student.Account] {
			continue
		}
		seen[student.Account] = true
		students = append(students, downloadStudent{Account: student.Account, Name: student.Name})
	}
	return students
}

// existingDownloadFiles lists the files this download would write that the folder already holds.
func existingDownloadFiles(folder string, names map[string]string) ([]string, bool, error) {
	info, err := os.Stat(folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errors.New("Cannot read the download folder.")
	}
	if !info.IsDir() {
		return nil, true, errors.New("A file with the download folder's name is in the way. Choose another folder.")
	}
	wanted := []string{indexFileName}
	for _, name := range names {
		wanted = append(wanted, name)
	}
	existing := []string{}
	for _, name := range wanted {
		if _, err := os.Stat(filepath.Join(folder, name)); err == nil {
			existing = append(existing, name)
		}
	}
	return existing, true, nil
}

// writePrivateFile writes one of the students' files through a temporary file and renames it, so a half-written file is never
// left behind. The files hold students' names and answers, so they are private.
func writePrivateFile(path string, data []byte) error {
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		os.Remove(temporary)
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		os.Remove(temporary)
		return err
	}
	return nil
}

// renderSubmission is the student's file: the exam with their answers filled in, or (when the source is missing or no longer
// matches) the answers listed under their slot IDs. reason is set when the source was available but had to be left out.
func renderSubmission(detail examDetail, sub submission, locks []LockRecord, now time.Time) (data []byte, reason string, err error) {
	answers := map[string]string{}
	sequence := int64(0)
	if sub.Version != nil {
		answers, sequence = sub.Version.Answers, sub.Version.Sequence
	}
	if answers == nil {
		answers = map[string]string{}
	}
	header := submissionHeader(detail, sub, locks, sequence, now)
	if detail.SourceMarkdown != nil {
		filled, err := examdoc.FillChecked([]byte(*detail.SourceMarkdown), answers, detail.Content.SlotIDs(), header)
		if err == nil {
			return filled, "", nil
		}
		reason = err.Error()
	}
	filled, err := examdoc.Fallback(detail.Content, answers, header)
	if err != nil {
		return nil, "", errors.New("The answers do not match the exam's stored questions.")
	}
	return filled, reason, nil
}

func submissionHeader(detail examDetail, sub submission, locks []LockRecord, sequence int64, now time.Time) string {
	var out strings.Builder
	out.WriteString("---\n")
	fmt.Fprintf(&out, "exam: %s\n", yamlString(detail.Title))
	fmt.Fprintf(&out, "class: %s\n", yamlString(detail.ClassName))
	fmt.Fprintf(&out, "student: %s\n", yamlString(sub.StudentName))
	fmt.Fprintf(&out, "account_number: %s\n", yamlString(sub.AccountNumber))
	fmt.Fprintf(&out, "status: %s\n", yamlString(statusPhrase(sub)))
	fmt.Fprintf(&out, "submitted_at: %s\n", yamlString(localStamp(*sub.SubmittedAt)))
	fmt.Fprintf(&out, "answer_version: %d\n", sequence)
	// The locks of the exam: how many times it was locked, and, for each unlock, what the proctor said and gave back.
	fmt.Fprintf(&out, "times_locked: %d\n", lockCount(locks))
	listed := false
	for _, record := range locks {
		if record.Type != "unlocked" {
			continue
		}
		if !listed {
			out.WriteString("unlocks:\n")
			listed = true
		}
		fmt.Fprintf(&out, "  - reason: %s\n", yamlString(record.OperatorReason))
		fmt.Fprintf(&out, "    minutes_given_back: %s\n", minutesGivenBack(record.ExtendedMillis))
	}
	fmt.Fprintf(&out, "downloaded_at: %s\n", yamlString(localStamp(now)))
	out.WriteString("---")
	return out.String()
}

// minutesGivenBack is the time an unlock gave back, in minutes to one decimal: 30 seconds are 0.5, not 0.
func minutesGivenBack(millis int64) string {
	return strconv.FormatFloat(math.Round(float64(millis)/6000)/10, 'f', -1, 64)
}

// lockCount is how many times the exam was locked.
func lockCount(locks []LockRecord) int {
	count := 0
	for _, record := range locks {
		if record.Type == "locked" {
			count++
		}
	}
	return count
}

// indexHeader is the exam's and the class's front matter, without the student fields.
func indexHeader(detail examDetail, now time.Time) string {
	return "---\n" +
		"exam: " + yamlString(detail.Title) + "\n" +
		"class: " + yamlString(detail.ClassName) + "\n" +
		"downloaded_at: " + yamlString(localStamp(now)) + "\n" +
		"---"
}

// statusPhrase says how the student's session ended, in words.
func statusPhrase(sub submission) string {
	switch sub.Reason {
	case "explicit_submit":
		return "submitted by the student"
	case "grace_expired":
		return "submitted when time ran out"
	case "end_time_reached":
		return "submitted at the exam end time (end_time_reached)"
	case "force_submit":
		if reason := strings.TrimSpace(sub.OperatorReason); reason != "" {
			return "submitted by the proctor: " + reason
		}
		return "submitted by the proctor"
	default:
		return "submitted"
	}
}

// indexStatus is the short status shown in _index.md.
func indexStatus(reason string) string {
	switch reason {
	case "grace_expired":
		return "time ran out"
	case "end_time_reached":
		return "exam end time (end_time_reached)"
	case "force_submit":
		return "submitted by proctor"
	default:
		return "submitted"
	}
}

// renderIndex is the grading checklist of a complete download: one row per student with their status and file.
func renderIndex(detail examDetail, roster Roster, names map[string]string, now time.Time) ([]byte, error) {
	return buildIndex(detail, roster, names, false, nil, now)
}

// buildIndex writes the checklist of either format. A complete download links the file of every finished student. An
// answers-only one (answersOnly) links a file only when outcomes say this run wrote it, adds a column saying what happened to
// each file, and lists the fields that need a look.
func buildIndex(detail examDetail, roster Roster, names map[string]string, answersOnly bool, outcomes map[string]exportOutcome, now time.Time) ([]byte, error) {
	rows := indexRows(roster, names, answersOnly, outcomes)
	var out strings.Builder
	writeIndexHeading(&out, detail, roster, answersOnly, now)
	for _, entry := range rows {
		link := "—"
		if entry.file != "" {
			link = "[" + entry.file + "](" + entry.file + ")"
		}
		if answersOnly {
			fmt.Fprintf(&out, "| %s | %s | %s | %s | %s | %s | %s |\n", tableCell(entry.name), tableCell(entry.account), tableCell(entry.status), tableCell(entry.submitted), tableCell(entry.locks), tableCell(entry.export), link)
		} else {
			fmt.Fprintf(&out, "| %s | %s | %s | %s | %s | %s |\n", tableCell(entry.name), tableCell(entry.account), tableCell(entry.status), tableCell(entry.submitted), tableCell(entry.locks), link)
		}
	}
	if answersOnly {
		writeFieldsToCheck(&out, rows)
	}
	return []byte(out.String()), nil
}

// indexRow is one student's row of the checklist.
type indexRow struct {
	name, key, account, status, submitted, file, locks, export string
	warnings                                                   []examdoc.AnswersOnlyWarning
}

// indexRows is a row for every student with a session and for every one who never logged in, in name order.
func indexRows(roster Roster, names map[string]string, answersOnly bool, outcomes map[string]exportOutcome) []indexRow {
	rows := []indexRow{}
	for _, session := range roster.Sessions {
		rows = append(rows, sessionIndexRow(session, names, answersOnly, outcomes))
	}
	for _, student := range roster.Missing {
		rows = append(rows, indexRow{name: student.Name, account: student.Account, status: "never logged in", submitted: "—", export: "—"})
	}
	for i := range rows {
		rows[i].key = nameSortKey(rows[i].name)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].key != rows[j].key {
			return rows[i].key < rows[j].key
		}
		if rows[i].name != rows[j].name {
			return rows[i].name < rows[j].name
		}
		return rows[i].account < rows[j].account
	})
	return rows
}

// sessionIndexRow is the row of a student with a session. A finished student's file is linked by a complete download, and
// by an answers-only one only when this run wrote it.
func sessionIndexRow(session Session, names map[string]string, answersOnly bool, outcomes map[string]exportOutcome) indexRow {
	entry := indexRow{name: session.Name, account: session.Account, submitted: "—", export: "—"}
	switch {
	case session.Final != nil:
		entry.status = indexStatus(session.Final.Reason)
		entry.submitted = localStamp(session.Final.SubmittedAt)
		entry.locks = lockSummary(session.Locks)
		if !answersOnly {
			entry.file = names[session.Account]
			break
		}
		switch outcome := outcomes[session.Account]; {
		case outcome.written:
			entry.export, entry.file, entry.warnings = "written", names[session.Account], outcome.warnings
		case outcome.failure != "":
			entry.export = "failed: " + outcome.failure
		default:
			entry.export = "not written"
		}
	case unfinishedState(session) == "finishing":
		entry.status = "still finishing"
		entry.export = "skipped"
	default:
		entry.status = "still working"
		entry.export = "skipped"
	}
	return entry
}

// writeIndexHeading writes the checklist's front matter, the exam's end times, what the checklist holds and its table's
// header.
func writeIndexHeading(out *strings.Builder, detail examDetail, roster Roster, answersOnly bool, now time.Time) {
	if answersOnly {
		out.WriteString(answersOnlyIndexHeader(detail, now))
	} else {
		out.WriteString(indexHeader(detail, now))
	}
	out.WriteString("\n\n")
	if detail.EndsAt != nil {
		fmt.Fprintf(out, "Exam end time: %s.\n\n", localStamp(*detail.EndsAt))
	}
	for _, session := range roster.Sessions {
		if session.EndsAt != nil && (detail.EndsAt == nil || !session.EndsAt.Equal(*detail.EndsAt)) {
			fmt.Fprintf(out, "Exam end time for %s: %s (at submission).\n\n", tableCell(session.Account), localStamp(*session.EndsAt))
		}
	}
	out.WriteString("Students of " + tableCell(detail.ClassName) + " in " + tableCell(detail.Title) + ", in name order. ")
	if answersOnly {
		out.WriteString("This is an answers-only export: each student's file holds their saved answers and field labels, without the exam's questions, so grading also needs the original exam. ")
		out.WriteString("This checklist is for the instructor; do not hand it to students. ")
		out.WriteString("A finished session is linked only when its file was written in this download; the others are listed so every student can be checked off.\n\n")
		out.WriteString("| Student | Account | Status | Submitted | Locks | Export | File |\n")
		out.WriteString("|---------|---------|--------|-----------|-------|--------|------|\n")
	} else {
		out.WriteString("Finished sessions have a file; the others are listed so every student can be checked off.\n\n")
		out.WriteString("| Student | Account | Status | Submitted | Locks | File |\n")
		out.WriteString("|---------|---------|--------|-----------|-------|------|\n")
	}
}

// writeFieldsToCheck lists, after an answers-only checklist, the students whose fields have no saved value or whose saved
// answers match no field.
func writeFieldsToCheck(out *strings.Builder, rows []indexRow) {
	header := false
	for _, entry := range rows {
		missing, unmapped := exportNotes(entry.warnings)
		if missing == "" && unmapped == "" {
			continue
		}
		if !header {
			out.WriteString("\n## Fields to check\n\n")
			out.WriteString("Fields marked missing have no saved value: the snapshot does not say the student left them blank. Saved answers that match no field are kept in the student's file under Unmapped saved answers.\n\n")
			out.WriteString("| Student | Account | Fields with no saved value | Saved keys that match no field |\n")
			out.WriteString("|---------|---------|----------------------------|--------------------------------|\n")
			header = true
		}
		fmt.Fprintf(out, "| %s | %s | %s | %s |\n", tableCell(entry.name), tableCell(entry.account), tableCell(missing), tableCell(unmapped))
	}
}

// lockSummary is what the checklist says about the locks of one exam: how many times, and why.
func lockSummary(locks []LockRecord) string {
	count := 0
	reasons := []string{}
	for _, record := range locks {
		if record.Type != "locked" {
			continue
		}
		count++
		reason := record.Reason
		if reason == "no_contact" {
			reason = "no contact"
		} else if reason == "network" {
			reason = "network change"
		} else if reason == "" {
			reason = "away"
		}
		reasons = append(reasons, reason)
	}
	if count == 0 {
		return "—"
	}
	return fmt.Sprintf("%d (%s)", count, strings.Join(reasons, ", "))
}

// tableCell keeps a value from ending or splitting a GFM table row.
func tableCell(value string) string {
	value = strings.ReplaceAll(value, "\\", `\\`)
	value = strings.ReplaceAll(value, "|", `\|`)
	value = strings.ReplaceAll(value, "\r", " ")
	value = strings.ReplaceAll(value, "\n", " ")
	if strings.TrimSpace(value) == "" {
		return "—"
	}
	return value
}

// yamlString quotes a front matter value, escaping what YAML reads specially inside double quotes.
func yamlString(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `"`, `\"`)
	value = strings.ReplaceAll(value, "\r", " ")
	value = strings.ReplaceAll(value, "\n", " ")
	return `"` + value + `"`
}

// localStamp is a time in the dashboard's time zone with its offset, like the rest of the dashboard.
func localStamp(t time.Time) string { return t.Local().Format("2006-01-02 15:04:05 -07:00") }
