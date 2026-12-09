package containerfile

import (
	"reflect"
	"strings"
	"testing"
)

// A line that is only the escape character, at the end of the file, is not an instruction.
func TestALoneEscapeIsNotAnInstruction(t *testing.T) {
	if _, err := Parse("FROM cbe/cpp20\n\\"); err == nil || err.Error() != "line 2: not an instruction" {
		t.Fatalf("err = %v", err)
	}
}

// A <<- here-document may indent the word that ends it with tabs; its body is kept as written.
func TestAnIndentedHereDocumentEndsAtItsTabbedWord(t *testing.T) {
	got, err := Parse("FROM cbe/cpp20\nRUN <<-EOF\n\techo one\n\tEOF\nUSER 1000\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []Instruction{
		{Line: 1, EndLine: 1, Command: "FROM", Args: "cbe/cpp20"},
		{Line: 2, EndLine: 4, Command: "RUN", Args: "<<-EOF\n\techo one"},
		{Line: 5, EndLine: 5, Command: "USER", Args: "1000"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// A file that cannot be parsed is one problem, the parser's, and nothing else.
func TestCheckSaysWhyAFileCannotBeRead(t *testing.T) {
	got := Check("FROM cbe/cpp20\x00\n", "cbe/cpp20")
	if want := (Result{Problems: []string{"the Containerfile has a null byte: it is not text"}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// A command of one word installs nothing; sudo, env and VAR=value before an installer are passed over; npm i and yarn add
// install; a long list of names is cut after six.
func TestMoreInstallWarnings(t *testing.T) {
	for run, want := range map[string]string{
		"make": "",
		"sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y make": "line 2: apt-get installs make without a version (write name=version): a rebuild may not give the same image",
		"npm i lodash":                       "line 2: npm installs lodash without a version (write name@version): a rebuild may not give the same image",
		"yarn add react":                     "line 2: yarn installs react without a version (write name@version): a rebuild may not give the same image",
		"apt-get install -y a b c d e f g h": "line 2: apt-get installs a, b, c, d, e, f, and 2 more without a version (write name=version): a rebuild may not give the same image",
	} {
		got := Check("FROM cbe/cpp20\nRUN "+run+"\n", "cbe/cpp20")
		if len(got.Problems) > 0 || strings.Join(got.Warnings, "\n") != want {
			t.Errorf("%s: problems %q, warnings %q, want %q", run, got.Problems, got.Warnings, want)
		}
	}
}
