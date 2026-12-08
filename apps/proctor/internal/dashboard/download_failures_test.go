package dashboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The stored Markdown is from another version of the exam: every file lists the answers without the questions, and the
// download says so once, not once per student.
func TestDownloadWarnsOnceWhenTheStoredMarkdownNoLongerMatches(t *testing.T) {
	f := newDownloadFixture(t)
	f.addFinishedSession("dddddddd-dddd-4ddd-8ddd-dddddddddddd", "0015", "Second Student")
	stale := "---\ntitle: Exam one\nduration: 10m\npoints: 10\n---\n\n## Exercise {points=10}\n\nValue: {{b}}\n"
	f.setSource(&stale)
	f.chosenFolder = t.TempDir()
	f.choose(t)
	result, err := f.DownloadSubmissions(examID, testFolderName, false, true)
	if err != nil || len(result.Files) != 2 || len(result.Failed) != 0 {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "stored Markdown no longer matches its stored answers") || !strings.Contains(result.Warnings[0], `"1.a"`) {
		t.Fatalf("warnings = %q", result.Warnings)
	}
	for name, want := range map[string]string{"Jose_Nunez_Martinez.md": "**1.a:** `16`", "Second_Student.md": "**1.a:** `7`"} {
		if content := readText(t, filepath.Join(result.Folder, name)); !strings.Contains(content, want) || strings.Contains(content, "Value:") {
			t.Errorf("%s is not the answers without the questions:\n%s", name, content)
		}
	}
}

// A student's file or the index that cannot be written is a failure of that file alone; nothing half-written is left behind.
func TestDownloadReportsFilesItCannotWrite(t *testing.T) {
	f := newDownloadFixture(t)
	f.chosenFolder = t.TempDir()
	folder := filepath.Join(f.choose(t), testFolderName)
	// A file cannot replace a folder of the same name.
	for _, name := range []string{"Jose_Nunez_Martinez.md", indexFileName} {
		if err := os.MkdirAll(filepath.Join(folder, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	result, err := f.DownloadSubmissions(examID, testFolderName, true, true)
	if err != nil {
		t.Fatal(err)
	}
	want := []DownloadFailure{
		{StudentName: "José Ñúñez Martínez", AccountNumber: "0012", Error: "Cannot write the file."},
		{StudentName: indexFileName, Error: "Cannot write the file."},
	}
	if len(result.Files) != 0 || len(result.Failed) != 2 || result.Failed[0] != want[0] || result.Failed[1] != want[1] {
		t.Fatalf("result = %+v", result)
	}
	if progress := f.DownloadProgress(); progress != (DownloadProgress{Done: 1, Total: 1}) {
		t.Fatalf("progress = %+v", progress)
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Errorf("a temporary file was left behind: %s", entry.Name())
		}
	}
}

// A file where the download folder should be stops the download before anything is written, and the progress no longer
// says a download is preparing.
func TestDownloadRefusesAFileInPlaceOfItsFolder(t *testing.T) {
	f := newDownloadFixture(t)
	f.chosenFolder = t.TempDir()
	path := filepath.Join(f.choose(t), testFolderName)
	if err := os.WriteFile(path, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.DownloadSubmissions(examID, testFolderName, true, true); err == nil || !strings.Contains(err.Error(), "in the way") {
		t.Fatalf("err = %v", err)
	}
	if progress := f.DownloadProgress(); progress != (DownloadProgress{}) {
		t.Fatalf("progress = %+v", progress)
	}
	if content, err := os.ReadFile(path); err != nil || string(content) != "notes" {
		t.Fatalf("the file in the way changed: %q, %v", content, err)
	}
	if err := f.OpenDownloadFolder(); err == nil || len(f.opened) != 0 {
		t.Fatalf("a download that wrote nothing made a folder openable: %v, %v", f.opened, err)
	}
}

// A submission for an account the roster does not list is still written, under a name made from the submission itself.
func TestDownloadNamesASubmissionTheRosterDoesNotList(t *testing.T) {
	f := newDownloadFixture(t)
	f.server.mu.Lock()
	sub := f.server.subs[finishedSession]
	sub.AccountNumber, sub.StudentName = "0099", "Other Name"
	f.server.subs[finishedSession] = sub
	f.server.mu.Unlock()
	f.chosenFolder = t.TempDir()
	f.choose(t)
	result, err := f.DownloadSubmissions(examID, testFolderName, false, true)
	name := normalizeFileName("Other Name", "0099") + ".md"
	if err != nil || len(result.Files) != 1 || result.Files[0] != name || len(result.Failed) != 0 {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if content := readText(t, filepath.Join(result.Folder, name)); !strings.Contains(content, `account_number: "0099"`) {
		t.Fatalf("%s:\n%s", name, content)
	}
}
