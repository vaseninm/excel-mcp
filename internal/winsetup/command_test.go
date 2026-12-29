package winsetup

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"excel-mcp/internal/setup"
)

func TestCommandLineSurvivesWindowsParsing(t *testing.T) {
	for want, arguments := range map[string][]string{
		`serve --config "C:\Users\A B\runtime.json"`: {"serve", "--config", `C:\Users\A B\runtime.json`},
		`"C:\a b\\" "" "say \"x\\\"" C:\c\`:          {`C:\a b\`, "", `say "x\"`, `C:\c\`},
	} {
		if got := commandLine(arguments); got != want {
			t.Fatalf("%s\n%s", got, want)
		}
	}
}

func TestTaskDefinitionIsReadableAndRecognized(t *testing.T) {
	program := Program{Executable: `C:\Users\Иван & Ко\x.exe`, Arguments: []string{"serve", "--config", `C:\Users\Иван & Ко\runtime.json`}}
	raw, mark := taskXML("S-1-5-21-1-2-3-1001", program)
	units := make([]uint16, len(raw)/2-1)
	if err := binary.Read(bytes.NewReader(raw[2:]), binary.LittleEndian, units); err != nil || raw[0] != 0xff || raw[1] != 0xfe {
		t.Fatal("not UTF-16 with a mark", err)
	}
	var task struct {
		User      string `xml:"Triggers>LogonTrigger>UserId"`
		Command   string `xml:"Actions>Exec>Command"`
		Arguments string `xml:"Actions>Exec>Arguments"`
	}
	decoder := xml.NewDecoder(strings.NewReader(string(utf16.Decode(units))))
	decoder.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) { return input, nil }
	if err := decoder.Decode(&task); err != nil || task.User != "S-1-5-21-1-2-3-1001" || task.Command != program.Executable || task.Arguments != commandLine(program.Arguments) {
		t.Fatal(task, err)
	}
	disabled := bytes.Replace([]byte(string(utf16.Decode(units))), []byte("<Enabled>true</Enabled>\r\n    <Exec"), []byte("<Enabled>false</Enabled>\r\n    <Exec"), 1)
	if !sameTask(raw, mark) || sameTask(disabled, mark) {
		t.Fatal("own task was not recognized, or a disabled one was")
	}
	program.Arguments = program.Arguments[:1]
	if _, other := taskXML("S-1-5-21-1-2-3-1001", program); sameTask(raw, other) {
		t.Fatal("another definition was taken for this one")
	}
}

func TestLocalFilesReplaceOnlyWhatWasRead(t *testing.T) {
	name, files := filepath.Join(t.TempDir(), "settings.json"), LocalFiles{}
	if _, err := files.Read(name); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if err := files.Replace(name, []byte("x"), []byte("y")); !errors.Is(err, ErrChanged) {
		t.Fatal("wrote over a file that is gone", err)
	}
	if err := files.Replace(name, nil, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := files.Replace(name, nil, []byte("two")); !errors.Is(err, ErrChanged) {
		t.Fatal("wrote over a file that appeared", err)
	}
	if err := files.Replace(name, []byte("one"), []byte("two")); err != nil {
		t.Fatal(err)
	}
	if err := files.Replace(name, []byte("one"), []byte("three")); !errors.Is(err, ErrChanged) {
		t.Fatal("lost a change made by someone else", err)
	}
	if raw, err := files.Read(name); err != nil || string(raw) != "two" {
		t.Fatal(string(raw), err)
	}
	if names, err := files.Names(filepath.Dir(name)); err != nil || len(names) != 1 {
		t.Fatal("temporary files are left", names, err)
	}
	link := name + ".link"
	if err := os.Symlink(name, link); err != nil {
		t.Skip("links are not allowed here")
	}
	if kind, err := files.Kind(link); err != nil || kind != Other {
		t.Fatal(kind, err)
	}
	if _, err := files.Read(link); err == nil {
		t.Fatal("followed a link")
	}
}

func TestEraseIsFinishedByTheNextOne(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "excel-live-mcp")
	for _, name := range []string{folder, folder + ".unfinished-1", folder + ".removed-1", folder + "-other"} {
		if err := os.MkdirAll(filepath.Join(name, "tls"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := eraseFolder(folder, time.Now()); err != nil {
			t.Fatal(err)
		}
		if names, err := (LocalFiles{}).Names(filepath.Dir(folder)); err != nil || len(names) != 1 || names[0] != "excel-live-mcp-other" {
			t.Fatal("wrong folders are left", names, err)
		}
	}
}

func TestABusyDataFolderIsNotCalledDamaged(t *testing.T) {
	if got := problems(failed("STATE_REVIEW", setup.ErrStateLocked)); got[0].Code != "BUSY" {
		t.Fatal(got)
	}
}

func TestCommandRefusesUnclearRequests(t *testing.T) {
	for _, test := range []struct{ action, input string }{
		{"apply", ""}, {"apply", `{"version":1}`}, {"apply", `{"version":2,"apply":{}}`}, {"apply", `{"version":1,"apply":{"force":true}}`},
		{"connect", `{"version":1,"apply":{}}`}, {"erase", ""},
	} {
		var output, diagnostics bytes.Buffer
		if code := Command(t.Context(), []string{test.action}, strings.NewReader(test.input), &output, &diagnostics, Engine{}, nil); code != 2 || output.Len() != 0 {
			t.Fatal(test, code, output.String())
		}
	}
	for code, list := range map[int][]commandProblem{0: nil, 1: {{Code: "A", Client: "codex"}, {Code: "B"}}, ExitEntriesLeft: {{Code: "A", Client: "codex"}}} {
		if exitCode(list) != code {
			t.Fatal("wrong exit code", list)
		}
	}
	var marked bytes.Buffer
	busyNow := func() (func(), error) { return nil, errors.New("busy") }
	if Command(t.Context(), []string{"connect"}, strings.NewReader("\ufeff{\"version\":1,\"panel_request\":{}}"), &marked, io.Discard, Engine{Machine: emptyMachine{}, Files: LocalFiles{}}, busyNow) != 1 {
		t.Fatal("a request with a byte order mark was refused")
	}
	var output bytes.Buffer
	busy := func() (func(), error) { return nil, errors.New("busy") }
	if code := Command(t.Context(), []string{"stop"}, nil, &output, io.Discard, Engine{}, busy); code != 1 || !strings.Contains(output.String(), `"BUSY"`) {
		t.Fatal(code, output.String())
	}
}

func TestEveryProblemIsReported(t *testing.T) {
	got := problems(errors.Join(&Problem{Code: "A", Client: setup.ClientCodex}, &Problem{Code: "B", Err: errors.Join(errors.New("x"), errors.New("y"))}))
	if len(got) != 2 || got[0] != (commandProblem{"A", setup.ClientCodex}) || got[1].Code != "B" || problems(io.EOF)[0].Code != "UNKNOWN" || len(problems(nil)) != 0 {
		t.Fatal(got)
	}
}

func TestVersionsAreComparedAsNumbers(t *testing.T) {
	if !olderVersion("16.0.4266.1001", MinimumExcel) || olderVersion("16.0.12527.20000", MinimumExcel) || olderVersion("16.0.17928.1", MinimumExcel) || olderVersion("unknown", MinimumExcel) {
		t.Fatal("wrong order of versions")
	}
}

type emptyMachine struct{}

func (emptyMachine) Excel() Excel              { return Excel{} }
func (emptyMachine) WebView() bool             { return false }
func (emptyMachine) Environment(string) string { return "" }
func (emptyMachine) Program(string) bool       { return false }
