package dashboard

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// graderFrames are the first lines of every traceback of a Python check: the grader's own call of the student's function.
const graderFrames = `Traceback (most recent call last):
  File "/grading/casos.py", line 94, in <module>
    CASOS[numero]()
  File "/grading/casos.py", line 29, in pilas
    comparar(sumar_pila(datos), total)
             ^^^^^^^^^^^^^^^^^
`

const sumTraceback = graderFrames + `  File "/work/pila.py", line 9, in sumar_pila
    total = sum(len, 0)
            ^^^^^^^^^^^
TypeError: 'builtin_function_or_method' object is not iterable`

// block is a details block as a test writes it: "kind" or "code:language", then the text.
func block(kind, text string) string { return "[" + kind + "]\n" + text + "\n" }

func showDetails(details []EvaluationDetail) string {
	var out strings.Builder
	for _, detail := range details {
		kind := detail.Kind
		if detail.Lang != nil {
			kind += ":" + *detail.Lang
		}
		out.WriteString(block(kind, detail.Text))
	}
	return out.String()
}

func TestDetailsFromLog(t *testing.T) {
	names := []string{"Pila vacía", "Un elemento", "Muchos elementos, en orden", "Números negativos", "Pila llena y desborde"}
	var longTranscript, longKept strings.Builder
	for i := range 20 {
		lines := fmt.Sprintf("\n./pila.cpp:%d:7: error: ‘tope’ was not declared in this scope\n   18 |       tope = datos.size();", 10+i)
		longTranscript.WriteString(lines)
		if i < 14 {
			longKept.WriteString(lines)
		}
	}

	for _, test := range []struct{ name, log, want string }{
		{"nothing", " \n\n", ""},
		{"one traceback shared by five checks",
			strings.Join(names, ": "+sumTraceback+"\n") + ": " + sumTraceback + "\n",
			block("code:python", "total = sum(len, 0)") +
				block("output", strings.Join(names, ", ")+":\npila.py, línea 9, en sumar_pila\nTypeError: 'builtin_function_or_method' object is not iterable")},
		{"two tracebacks, in the order of their first check, between plain checks",
			"Uno: OK\nDos: " + sumTraceback + "\nTres: OK\nCuatro: " + graderFrames +
				"  File \"/work/util/suma.py\", line 3, in sumar\n    total += 1\n    ^^^^^\n  File \"/work/util/suma.py\", line 8, in dividir\n    return a / b\n           ~~^~~\nZeroDivisionError: division by zero" +
				"\nCinco: " + sumTraceback + "\nSeis: OK",
			block("output", "Uno: OK") +
				block("code:python", "total = sum(len, 0)") +
				block("output", "Dos, Cinco:\npila.py, línea 9, en sumar_pila\nTypeError: 'builtin_function_or_method' object is not iterable") +
				block("output", "Tres: OK") +
				block("code:python", "total += 1\nreturn a / b") +
				block("output", "Cuatro:\nutil/suma.py, línea 3, en sumar\nutil/suma.py, línea 8, en dividir\nZeroDivisionError: division by zero") +
				block("output", "Seis: OK")},
		{"a syntax error has no function",
			"Un elemento: " + graderFrames + "  File \"/work/cola.py\", line 22\n    if largo > 2 and :\n                     ^\nSyntaxError: invalid syntax",
			block("code:python", "if largo > 2 and :") + block("output", "Un elemento:\ncola.py, línea 22\nSyntaxError: invalid syntax")},
		{"source of more than one line keeps its indentation",
			"Uno: " + graderFrames + "  File \"/work/a.py\", line 2, in f\n    g(1,\n    ~^^^\n      2)\n      ^^\nTypeError: no",
			block("code:python", "g(1,\n  2)") + block("output", "Uno:\na.py, línea 2, en f\nTypeError: no")},
		{"a file of an unknown language",
			"Uno: " + graderFrames + "  File \"/work/suma\", line 2, in f\n    g()\nTypeError: no",
			block("code", "g()") + block("output", "Uno:\nsuma, línea 2, en f\nTypeError: no")},
		{"recursion",
			"Uno: " + graderFrames + "    [Previous line repeated 2 more times]\n  File \"/work/a.py\", line 2, in f\n    f()\n  [Previous line repeated 993 more times]\nRecursionError: maximum recursion depth exceeded",
			block("code:python", "f()") + block("output", "Uno:\na.py, línea 2, en f\n[Previous line repeated 993 more times]\nRecursionError: maximum recursion depth exceeded")},
		{"a traceback with no frame of the student",
			"Uno: " + graderFrames + "TypeError: sumar_pila() takes 1 positional argument but 2 were given\nDos: " + graderFrames + "TypeError: sumar_pila() takes 1 positional argument but 2 were given",
			block("output", "Uno, Dos:\nTypeError: sumar_pila() takes 1 positional argument but 2 were given")},
		{"an error that reads like a check",
			"Uno: " + graderFrames + "AssertionError: esperado 3, obtenido 2\nDos: OK",
			block("output", "Uno:\nAssertionError: esperado 3, obtenido 2") + block("output", "Dos: OK")},
		// A grade program may keep only the first bytes of what each check printed: the next check follows at once.
		{"tracebacks cut before their error",
			"Uno: " + graderFrames + "  File \"/work/a.py\", line 2, in f\n    return valo\nDos: " + graderFrames + "  File \"/gradi\nTres: OK",
			block("code:python", "return valo") + block("output", "Uno:\na.py, línea 2, en f\n(salida recortada)") +
				block("output", "Dos:\nTraceback (most recent call last):\n(salida recortada)") + block("output", "Tres: OK")},
		{"a chained exception, without a name",
			sumTraceback + "\n\nDuring handling of the above exception, another exception occurred:\n\n" + graderFrames + "ValueError: otro",
			block("code:python", "total = sum(len, 0)") +
				block("output", "pila.py, línea 9, en sumar_pila\nTypeError: 'builtin_function_or_method' object is not iterable") +
				block("text", "During handling of the above exception, another exception occurred:") + block("output", "ValueError: otro")},

		{"a check whose name has a colon",
			"Borde: pila vacía: esperado (1, 2), obtenido (1, 1)",
			block("output", "Borde: pila vacía: esperado (1, 2), obtenido (1, 1)")},
		{"a traceback whose name has a colon",
			"Borde: pila vacía: " + sumTraceback,
			block("code:python", "total = sum(len, 0)") +
				block("output", "Borde: pila vacía:\npila.py, línea 9, en sumar_pila\nTypeError: 'builtin_function_or_method' object is not iterable")},
		{"all checks passed, with other line ends", "Uno: OK\r\nDos: OK\rTres: OK\n", block("output", "Uno: OK\nDos: OK\nTres: OK")},
		{"checks that took too long", "Uno: tiempo agotado\nDos: código 1", block("output", "Uno: tiempo agotado\nDos: código 1")},
		{"a check with an unknown detail, and a note",
			"Uno: OK\nDos: distinto\nBien hecho\nTres: OK",
			block("output", "Uno: OK\nDos: distinto") + block("text", "Bien hecho") + block("output", "Tres: OK")},

		{"a compiler transcript",
			"No compiló: In file included from /grading/casos.cpp:1:\n./pila.cpp: In function ‘int cima()’:\n./pila.cpp:18:7: error: ‘tope’ was not declared in this scope\n   18 |       tope = datos.size();\n      |       ^~~\n" +
				"/grading/casos.cpp: In function ‘int main()’:\n/grading/casos.cpp:12:5: error: no match\n   12 |     probar(p);\n      |     ^~~~~~\ncompilation terminated.",
			block("output", "No compiló:\n./pila.cpp: In function ‘int cima()’:\n./pila.cpp:18:7: error: ‘tope’ was not declared in this scope\n   18 |       tope = datos.size();\n      |       ^~~\ncompilation terminated.")},
		{"a long compiler transcript",
			"No compiló: In file included from /grading/casos.cpp:1:" + longTranscript.String(),
			block("output", "No compiló:"+longKept.String()+"\n./pila.cpp:24:7: error: ‘tope’ was not declared in this scope\n(salida recortada)")},
		{"errors only in the grader's file",
			"No compiló: /grading/casos.cpp: In function ‘int main()’:\n/grading/casos.cpp:12:5: error: ‘cima’ was not declared in this scope\n   12 |     cima(p);\n      |     ^~~~~\n./pila.cpp:3:5: note: ‘Cima’ declared here",
			block("output", "No compiló:\nerror: ‘cima’ was not declared in this scope\n./pila.cpp:3:5: note: ‘Cima’ declared here")},
		{"a transcript cut inside a character",
			"No compiló: In file included from /grading/casos.cpp:1:\n./pila.cpp:22:7: error: ‘largo’ was not declared in this scope\n   22 |       largo = datos.size();\n./pila.cpp:23:7: error: \uFFFD",
			block("output", "No compiló:\n./pila.cpp:22:7: error: ‘largo’ was not declared in this scope\n   22 |       largo = datos.size();\n(salida recortada)")},
		{"a transcript cut inside a message",
			"No compiló: ./cola.cpp:23:14: error: expected primary-expression",
			block("output", "No compiló:\n./cola.cpp:23:14: error: expected primary-expression\n(salida recortada)")},
		{"the linker",
			"No compiló: /usr/bin/ld: /tmp/ccX.o: in function `main':\ncasos.cpp:(.text+0x5a): undefined reference to `dibujar()'\ncollect2: error: ld returned 1 exit status",
			block("output", "No compiló:\n/usr/bin/ld: /tmp/ccX.o: in function `main':\ncasos.cpp:(.text+0x5a): undefined reference to `dibujar()'\ncollect2: error: ld returned 1 exit status")},
		{"crashes",
			"Uno: terminate called after throwing an instance of 'cv::Exception'\n  what():  OpenCV(4.6.0) ./modules/core/src/copy.cpp:320: error: (-215:Assertion failed) in function 'copyTo'\n" +
				"Dos: terminate called after throwing an instance of 'cv::Exception'\n  what():  OpenCV(4.6.0) ./modules/core/src/copy.cpp:320: error: (-215:Assertion failed) in function 'copyTo'\nTres: OK",
			block("output", "Uno, Dos:\nterminate called after throwing an instance of 'cv::Exception'\n  what():  OpenCV(4.6.0) ./modules/core/src/copy.cpp:320: error: (-215:Assertion failed) in function 'copyTo'") +
				block("output", "Tres: OK")},

		{"a free-form log", "3/5 tests passed\nRevisa: `open`\n", block("text", "3/5 tests passed\nRevisa: `open`")},
		{"JSON", "{\n  \"casos\": 3,\n  \"nota\": \"bien\"\n}", block("text", "{\n  \"casos\": 3,\n  \"nota\": \"bien\"\n}")},
		{"a free-form log with the grader's frames and paths",
			"Falló la lectura de '/grading/datos/a.txt'\n  File \"/grading/casos.py\", line 3, in leer\n    secreto()\nfin",
			block("text", "Falló la lectura de '…'\nfin")},
		{"only the grader's frames", "  File \"/grading/casos.py\", line 3, in leer\n    secreto()", block("text", "(salida recortada)")},
		{"cut by the server",
			"Uno: OK\nDos: esperado [1, 2" + serverLogCut, block("output", "Uno: OK\nDos: esperado [1, 2\n(salida recortada)")},
		{"cut by the server inside a traceback",
			"Uno: " + graderFrames + "  File \"/work/a.py\", line 2, in f" + serverLogCut, block("output", "Uno:\na.py, línea 2, en f\n(salida recortada)")},
	} {
		t.Run(test.name, func(t *testing.T) {
			details := detailsFromLog(test.log)
			if details == nil {
				t.Fatal("details is nil: it would be written as null, not []")
			}
			got := showDetails(details)
			if got != test.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, test.want)
			}
			if strings.Contains(got, "/grading") || strings.Contains(got, "comparar(") {
				t.Errorf("the student would see the grader's files:\n%s", got)
			}
		})
	}
}

// The blocks a grade program wrote are the report's, and its log is not read: only the grader's frames and paths are taken out of them.
func TestTheReportPrefersTheDetailsOfTheGradeProgram(t *testing.T) {
	log := "Uno: " + sumTraceback
	for _, test := range []struct {
		name    string
		details []EvaluationDetail
		want    string
	}{
		{"none: the log is read", nil, showDetails(detailsFromLog(log))},
		{"an empty list: nothing to add", []EvaluationDetail{}, ""},
		{"its own blocks", []EvaluationDetail{{Kind: "code", Text: "total = 0", Lang: new("python")}, {Kind: "code", Text: "x"}, {Kind: "note", Text: "Revisa `sum`.", Tone: new("warning")}},
			block("code:python", "total = 0") + block("code", "x") + block("note", "Revisa `sum`.")},
		{"a whole traceback", []EvaluationDetail{{Kind: "output", Text: sumTraceback}, {Kind: "text", Text: "No existe /grading/datos/a.txt"}, {Kind: "output", Text: "  File \"/grading/casos.py\", line 3\n    secreto()"}},
			block("output", "Traceback (most recent call last):\n  File \"/work/pila.py\", line 9, in sumar_pila\n    total = sum(len, 0)\n            ^^^^^^^^^^^\nTypeError: 'builtin_function_or_method' object is not iterable") +
				block("text", "No existe …")},
	} {
		run := Grading{Results: []GradingResult{{TodoID: "t1", Known: true, Log: log, Details: test.details}}}
		rows := studentEvaluationRows([]GradingTodo{{ID: "t1"}}, run, nil)
		details := reportDetails(rows[0])
		if got := showDetails(details); got != test.want || details == nil {
			t.Errorf("%s:\n%s\nwant\n%s", test.name, got, test.want)
		}
	}
	note := reportDetails(evaluationRow{details: []EvaluationDetail{{Kind: "note", Text: "a", Tone: new("error")}}})
	if len(note) != 1 || note[0].Tone == nil || *note[0].Tone != "error" {
		t.Errorf("the tone of a note is lost: %+v", note)
	}
}

func TestEvaluationDetailWritesOnlyTheKeysOfItsKind(t *testing.T) {
	for _, test := range []struct {
		detail EvaluationDetail
		want   string
	}{
		{EvaluationDetail{Kind: "text", Text: "a"}, `{"kind":"text","text":"a"}`},
		{EvaluationDetail{Kind: "code", Text: "a"}, `{"kind":"code","text":"a","lang":null}`},
		{EvaluationDetail{Kind: "code", Text: "a", Lang: new("python")}, `{"kind":"code","text":"a","lang":"python"}`},
		{EvaluationDetail{Kind: "note", Text: "a", Tone: new("info")}, `{"kind":"note","text":"a","tone":"info"}`},
	} {
		got, err := json.Marshal(test.detail)
		if err != nil || string(got) != test.want {
			t.Errorf("got %s (%v), want %s", got, err, test.want)
		}
	}
}
