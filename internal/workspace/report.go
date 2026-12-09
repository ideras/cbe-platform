package workspace

import (
	"context"
	"fmt"
	"path"
	"strings"
	"time"
)

// maxReportBytes bounds what a report holds of the student's files: past it the rest are listed by name only.
const maxReportBytes = 8 << 20

var fenceLanguages = map[string]string{
	"c": "c", "h": "c", "cc": "cpp", "cpp": "cpp", "cxx": "cpp", "hpp": "cpp", "hh": "cpp", "hxx": "cpp", "py": "python", "s": "asm", "asm": "asm",
	"sh": "sh", "md": "markdown", "json": "json", "txt": "", "java": "java", "js": "javascript", "rs": "rust", "go": "go", "html": "html", "css": "css", "xml": "xml", "yml": "yaml", "yaml": "yaml",
}

// fenceFor is a code fence that the file's own text cannot close: longer than any run of backticks in it.
func fenceFor(content string) string {
	longest, run := 0, 0
	for _, r := range content {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", max(3, longest+1))
}

// Report writes the Markdown report of a student's latest submission: the exam's instructions, the TODO list as the student ticked it
// (and it says that is theirs, not checked), what the session did, and each submitted text file as a fenced block. It is made from the
// submission as it was recorded, so it matches the zip of the same submission.
func (s *Service) Report(ctx context.Context, session string) (string, error) {
	in, err := s.reportInputs(ctx, session)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	fmt.Fprintf(&out, "# %s — student %s\n\n", in.exam.Title, in.info.Account)
	fmt.Fprintf(&out, "- Session: `%s`\n- Session status: %s\n", in.info.SessionID, in.info.Status)
	kind := "pressed Save"
	if in.latest.Kind == SubmissionFinal {
		kind = "made when the exam ended"
	}
	fmt.Fprintf(&out, "- Submission %d (%s): %s, snapshot %d, %d files, %d bytes\n", in.latest.ID, kind, reportTime(in.latest.SubmittedAt), in.latest.SnapshotID, in.latest.Files, in.latest.Bytes)
	fmt.Fprintf(&out, "- Submissions made: %d\n- Workspace restarts: %d\n\n", in.submissions, in.info.AgentRestarts)
	out.WriteString("## Instructions\n\n" + markdownOf(in.exam.Document.Content.Instructions) + "\n")
	writeReportTodos(&out, in.exam.Document.Content.Todos, in.done)
	writeReportTerminals(&out, in.terminals)
	s.writeReportFiles(&out, in.manifest)
	return out.String(), nil
}

// reportInputs is what a report is made of: the session, its exam, its latest submission and how many it made, the student's
// ticks and the session's terminals.
type reportInputs struct {
	info        SessionInfo
	exam        ExamRecord
	submissions int
	latest      SubmissionRecord
	manifest    Manifest
	done        map[string]bool
	terminals   []TerminalRecord
}

// reportInputs reads what the report of the session is made of. A session with no submission has no report: ErrNotFound.
func (s *Service) reportInputs(ctx context.Context, session string) (reportInputs, error) {
	var in reportInputs
	var err error
	if in.info, err = s.Repo.Session(ctx, session); err != nil {
		return reportInputs{}, err
	}
	if in.exam, err = s.Repo.Exam(ctx, in.info.ExamID); err != nil {
		return reportInputs{}, err
	}
	submissions, err := s.Repo.Submissions(ctx, session)
	if err != nil {
		return reportInputs{}, err
	}
	if len(submissions) == 0 {
		return reportInputs{}, ErrNotFound
	}
	in.submissions, in.latest = len(submissions), submissions[len(submissions)-1]
	if _, in.manifest, err = s.Manager.SubmissionManifest(ctx, in.latest.ID); err != nil {
		return reportInputs{}, err
	}
	if in.done, err = s.Repo.Todo(ctx, session); err != nil {
		return reportInputs{}, err
	}
	if in.terminals, err = s.Repo.Terminals(ctx, session); err != nil {
		return reportInputs{}, err
	}
	return in, nil
}

// reportTime is a time as the report writes it.
func reportTime(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05 UTC") }

// writeReportTodos writes the TODO list as the student ticked it, and says the ticks are theirs.
func writeReportTodos(out *strings.Builder, todos []Todo, done map[string]bool) {
	out.WriteString("## TODO list\n\nThe student's own ticks. They are self-reported and nothing checked them.\n\n")
	for _, item := range todos {
		box := "[ ]"
		if done[item.ID] {
			box = "[x]"
		}
		points := ""
		if item.Points != nil {
			points = fmt.Sprintf(" (%g points)", *item.Points)
		}
		fmt.Fprintf(out, "- %s %s%s\n", box, strings.TrimSpace(strings.ReplaceAll(markdownOf(item.TextHTML), "\n", " ")), points)
	}
	out.WriteString("\n")
}

// writeReportTerminals writes a table of the session's terminals, when it had any: how each ended, or that it has not, and how
// much it wrote.
func writeReportTerminals(out *strings.Builder, terminals []TerminalRecord) {
	if len(terminals) == 0 {
		return
	}
	out.WriteString("## Terminals\n\n| Kind | Started | Ended | Exit | Output |\n| --- | --- | --- | --- | --- |\n")
	for _, t := range terminals {
		ended, exit := "-", "-"
		if t.EndedAt != nil {
			ended = reportTime(*t.EndedAt)
		}
		if t.ExitCode != nil {
			exit = fmt.Sprint(*t.ExitCode)
		}
		note := fmt.Sprintf("%d bytes", t.Bytes)
		if t.Truncated {
			note += " (cut)"
		}
		fmt.Fprintf(out, "| %s | %s | %s | %s | %s |\n", t.Kind, reportTime(t.StartedAt), ended, exit, note)
	}
	out.WriteString("\n")
}

// writeReportFiles writes each submitted text file as a fenced block, up to maxReportBytes of them, then lists by name the
// files it left out and why.
func (s *Service) writeReportFiles(out *strings.Builder, manifest Manifest) {
	out.WriteString("## Files\n\n")
	size := 0
	var omitted []string
	for _, entry := range manifest.Entries {
		switch entry.Type {
		case "dir":
			continue
		case "link":
			omitted = append(omitted, fmt.Sprintf("`%s` is a symbolic link to `%s`", entry.Path, entry.Link))
			continue
		}
		file, err := s.Manager.readText(entry)
		if reason := reportOmission(entry, file, err, size); reason != "" {
			omitted = append(omitted, reason)
			continue
		}
		size += len(file.Content)
		extension := strings.ToLower(strings.TrimPrefix(path.Ext(entry.Path), "."))
		fence := fenceFor(file.Content)
		body := file.Content
		if body != "" && !strings.HasSuffix(body, "\n") {
			body += "\n"
		}
		fmt.Fprintf(out, "### `%s`\n\n%s%s\n%s%s\n\n", entry.Path, fence, fenceLanguages[extension], body, fence)
	}
	if len(omitted) > 0 {
		out.WriteString("### Not shown\n\n")
		for _, line := range omitted {
			out.WriteString("- " + line + "\n")
		}
	}
}

// reportOmission says why a file is left out of the report, or "" when it is shown: it could not be read, it is larger than
// 1 MiB or not text, or the report already holds size bytes and the file would take it past maxReportBytes.
func reportOmission(entry Entry, file FileContent, err error, size int) string {
	switch {
	case err != nil:
		return fmt.Sprintf("`%s` could not be read", entry.Path)
	case file.TooLarge:
		return fmt.Sprintf("`%s` is larger than 1 MiB (%d bytes)", entry.Path, entry.Size)
	case file.Binary:
		return fmt.Sprintf("`%s` is not text (%d bytes)", entry.Path, entry.Size)
	case size+len(file.Content) > maxReportBytes:
		return fmt.Sprintf("`%s` (%d bytes) is left out: the report holds at most %d MiB", entry.Path, entry.Size, maxReportBytes>>20)
	}
	return ""
}
