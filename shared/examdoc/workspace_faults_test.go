package examdoc

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"reflect"
	"testing"
	"testing/fstest"
)

var errFaulty = errors.New("faulty")

// faultyFS is a package where chosen paths fail: a folder that cannot be listed, a link that cannot be read, an entry whose
// details cannot be read and a file that cannot be read.
type faultyFS struct {
	fstest.MapFS
	unlistable, unreadableLink, noInfo, unreadable string
}

func (f faultyFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == f.unlistable {
		return nil, errFaulty
	}
	entries, err := f.MapFS.ReadDir(name)
	for i, entry := range entries {
		if path.Join(name, entry.Name()) == f.noInfo {
			entries[i] = noInfoEntry{entry}
		}
	}
	return entries, err
}

func (f faultyFS) ReadLink(name string) (string, error) {
	if name == f.unreadableLink {
		return "", errFaulty
	}
	return f.MapFS.ReadLink(name)
}

func (f faultyFS) ReadFile(name string) ([]byte, error) {
	if name == f.unreadable {
		return nil, errFaulty
	}
	return f.MapFS.ReadFile(name)
}

type noInfoEntry struct{ fs.DirEntry }

func (noInfoEntry) Info() (fs.FileInfo, error) { return nil, errFaulty }

func bundleProblems(t *testing.T, pkg fs.FS) []string {
	t.Helper()
	var problems []string
	bundle, ok := buildBundle(pkg, "project", func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) })
	if ok || bundle.Data != nil || bundle.Hash != "" {
		t.Fatalf("a package with problems was bundled: %v %+v", ok, bundle)
	}
	return problems
}

// What cannot be read is reported with its path, and the rest of the folder is still looked at: a folder with a name a bundle
// cannot hold is skipped whole, a folder that cannot be listed is reported once.
func TestABundleReportsWhatItCannotReadAndGoesOn(t *testing.T) {
	pkg := faultyFS{
		MapFS: fstest.MapFS{
			"project/bad\x01dir/x.txt":  {Data: []byte("x")},
			"project/fine.txt":          {Data: []byte("fine")},
			"project/link":              {Data: []byte("fine.txt"), Mode: fs.ModeSymlink | 0o777},
			"project/locked/a.txt":      {Data: []byte("a")},
			"project/noinfo.txt":        {Data: []byte("b")},
			"project/unreadable.txt":    {Data: []byte("c")},
			"project/zz/after-them.txt": {Data: []byte("z")},
		},
		unlistable: "project/locked", unreadableLink: "project/link", noInfo: "project/noinfo.txt", unreadable: "project/unreadable.txt",
	}
	want := []string{
		"project/bad\x01dir: the name has control characters",
		"project/link: the symbolic link cannot be read: faulty",
		"project/locked: faulty",
		"project/noinfo.txt: faulty",
		"project/unreadable.txt: the file cannot be read: faulty",
	}
	if got := bundleProblems(t, pkg); !reflect.DeepEqual(got, want) {
		t.Fatalf("problems:\n%q\nwant\n%q", got, want)
	}
}

// Links count as files too: a folder that goes over the limit with links is reported once, after the walk.
func TestABundleCountsLinksAgainstTheFileLimit(t *testing.T) {
	pkg := fstest.MapFS{"project/a-target": {Data: []byte("t")}}
	for i := range MaxBundleFiles {
		pkg[fmt.Sprintf("project/link%04d", i)] = &fstest.MapFile{Data: []byte("a-target"), Mode: fs.ModeSymlink | 0o777}
	}
	want := []string{fmt.Sprintf("project/ holds more than %d files; the limit is %d", MaxBundleFiles, MaxBundleFiles)}
	if got := bundleProblems(t, pkg); !reflect.DeepEqual(got, want) {
		t.Fatalf("problems:\n%q\nwant\n%q", got, want)
	}
}

// A package folder that cannot be listed is the only problem reported.
func TestAPackageThatCannotBeListedIsSaidSo(t *testing.T) {
	_, _, err := CompileWorkspaceFS(faultyFS{MapFS: fstest.MapFS{"workspace.md": {Data: []byte("x")}}, unlistable: "."})
	if want := (Problems{"the package folder cannot be read: faulty"}); !reflect.DeepEqual(err, want) {
		t.Fatalf("err = %#v, want %#v", err, want)
	}
}

// A folder that is gone by the time it is bundled is reported, not bundled empty.
func TestABundleOfAFolderThatIsGoneFails(t *testing.T) {
	want := []string{"project: open project: file does not exist"}
	if got := bundleProblems(t, fstest.MapFS{"workspace.md": {Data: []byte("x")}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("problems:\n%q\nwant\n%q", got, want)
	}
}
