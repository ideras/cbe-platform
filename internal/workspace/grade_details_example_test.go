//go:build linux

package workspace_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"exam-platform/internal/workspace"
)

// lab-pila is the example of a grade program that writes the details of the report, with the details.py that teachers copy into their exams.
const pilaGrading = example + "/lab-pila/grading"

func python(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	return path
}

// gradePila grades a pila.py ("" for none) and checks what holds for every submission: the server takes the details, and they show nothing of
// the grader's files.
func gradePila(t *testing.T, source string) []workspace.GradingResult {
	t.Helper()
	work := t.TempDir()
	if source != "" {
		if err := os.WriteFile(filepath.Join(work, "pila.py"), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	command := exec.Command(python(t), filepath.Join(pilaGrading, "grade"))
	command.Env = append(os.Environ(), "WORK="+work)
	out, err := command.Output()
	if err != nil {
		t.Fatalf("grade: %v\n%s", err, out)
	}
	results, _, _, err := workspace.ParseGrade(string(out), []workspace.Todo{{ID: "t1", Points: pts(6)}, {ID: "t2", Points: pts(4)}})
	if err != nil || len(results) != 2 {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, result := range results {
		if result.DetailsProblem != "" || len(result.Details) == 0 {
			t.Errorf("%s: %q, details %+v", result.TodoID, result.DetailsProblem, result.Details)
		}
		for _, detail := range result.Details {
			for _, secret := range []string{"grading", "cases.py", "getattr"} {
				if strings.Contains(detail.Text, secret) {
					t.Errorf("%s shows the grader's files: %+v", result.TodoID, detail)
				}
			}
		}
	}
	return results
}

// shown writes the blocks of a TODO as one text.
func shown(result workspace.GradingResult) string {
	var out strings.Builder
	for _, detail := range result.Details {
		out.WriteString("[" + strings.TrimRight(detail.Kind+" "+detail.Lang+detail.Tone, " ") + "]\n" + detail.Text + "\n")
	}
	return out.String()
}

func TestTheExampleWithDetailsShowsTheStudentTheirOwnCode(t *testing.T) {
	const good = "def sumar(pila):\n    return sum(pila)\n\ndef cima(pila):\n    return pila[-1] if pila else None\n"
	allPassed := []string{"[output]\nVarios elementos: OK\nPila vacía: OK\nNúmeros negativos: OK\n", "[output]\nVarios elementos: OK\nPila vacía: OK\n"}
	const broken = "pila.py, línea 2\nSyntaxError: '(' was never closed\n"
	for _, test := range []struct {
		name, source string
		points       [2]float64
		want         []string
	}{
		{"a good submission", good, [2]float64{6, 4}, allPassed},
		{"wrong, and an error in one case", "def sumar(pila):\n    return len(pila)\n\ndef cima(pila):\n    return pila[-1]\n", [2]float64{2, 2}, []string{
			"[output]\nVarios elementos: esperado 6, obtenido 3\nPila vacía: OK\nNúmeros negativos: esperado -1, obtenido 3\n",
			"[output]\nVarios elementos: OK\n[code python]\nreturn pila[-1]\n[output]\nPila vacía:\npila.py, línea 5, en cima\nIndexError: list index out of range\n" +
				"[note info]\n`cima` funciona con elementos. Revisa qué devuelve con una pila vacía.\n"}},
		{"a file that Python cannot read", "def sumar(pila):\n    return sum((pila)\n", [2]float64{0, 0}, []string{
			"[code python]\nreturn sum((pila)\n[output]\nVarios elementos, Pila vacía, Números negativos:\n" + broken,
			"[code python]\nreturn sum((pila)\n[output]\nVarios elementos, Pila vacía:\n" + broken}},
		{"no file", "", [2]float64{0, 0}, []string{
			"[output]\nVarios elementos, Pila vacía, Números negativos:\nModuleNotFoundError: No module named 'pila'\n",
			"[output]\nVarios elementos, Pila vacía:\nModuleNotFoundError: No module named 'pila'\n"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			for i, result := range gradePila(t, test.source) {
				if result.Points != test.points[i] || shown(result) != test.want[i] {
					t.Errorf("%s: %v points\n%s\nwant %v\n%s", result.TodoID, result.Points, shown(result), test.points[i], test.want[i])
				}
			}
		})
	}
}

// details.py is for any exam: here it is given what the checks of one in C++ print, and more than the server takes.
func TestTheDetailsHelperReadsACompilerAndKeepsToTheServersLimits(t *testing.T) {
	grading, err := filepath.Abs(pilaGrading)
	if err != nil {
		t.Fatal(err)
	}
	details := func(checks [][2]string) workspace.GradingResult {
		t.Helper()
		given, _ := json.Marshal(checks)
		command := exec.Command(python(t), "-B", "-c", `import json, sys; sys.path.insert(0, sys.argv[1])
from details import details
print(json.dumps({"t1": {"passed": False, "details": details(json.load(sys.stdin))}}))`, grading)
		command.Stdin = strings.NewReader(string(given))
		out, err := command.Output()
		if err != nil {
			t.Fatal(err)
		}
		results, _, _, err := workspace.ParseGrade(string(out), todos)
		if err != nil || results[0].DetailsProblem != "" || strings.Contains(shown(results[0]), grading) {
			t.Fatalf("%v %+v", err, results)
		}
		return results[0]
	}

	harness := grading + "/cases.cpp"
	for _, test := range []struct{ name, printed, want string }{
		{"the student's errors", "In file included from " + harness + ":1:\n./pila.cpp:3:5: error: ‘x’ was not declared\n    3 |     x = 1;\n" + harness + ":9:5: error: no match\n    9 |     probar(p);\n      |     ^~~~~~",
			"[output]\nNo compiló:\n./pila.cpp:3:5: error: ‘x’ was not declared\n    3 |     x = 1;\n"},
		{"errors only in the grader's file", harness + ": In function ‘int main()’:\n" + harness + ":9:5: error: ‘cima’ was not declared\n    9 |     cima(p);",
			"[output]\nNo compiló: error: ‘cima’ was not declared\n"},
		{"a long output", strings.Repeat("línea\n", 40), "[output]\nNo compiló:\n" + strings.Repeat("línea\n", 29) + "(salida recortada)\n"},
	} {
		if got := shown(details([][2]string{{"No compiló", test.printed}})); got != test.want {
			t.Errorf("%s:\n%s\nwant\n%s", test.name, got, test.want)
		}
	}

	var many [][2]string
	for i := range 200 {
		many = append(many, [2]string{"Caso", strings.Repeat("ñ", i+1) + "\nfin"})
	}
	got := details(many)
	if last := got.Details[len(got.Details)-1]; last.Text != "(salida recortada)" {
		t.Errorf("too many checks: the last of %d blocks is %+v", len(got.Details), last)
	}
}
