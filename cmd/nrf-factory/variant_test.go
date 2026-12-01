package main

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fatalCalls struct {
	dialogs []string
	exits   []int
}

const guiSubsystem = "gui"

// stubVariant must wrap every test that reaches fatal: on Windows the default
// dialog is a real MessageBoxW, which would hang a CI runner.
func stubVariant(t *testing.T, variant string) *fatalCalls {
	t.Helper()
	calls := &fatalCalls{}
	prevGUI, prevAllowed, prevDialog, prevExit := guiBuild, dialogAllowed, fatalDialog, exitProcess
	guiBuild = func() bool { return variant == guiSubsystem }
	dialogAllowed = func() bool { return true }
	fatalDialog = func(message string) { calls.dialogs = append(calls.dialogs, message) }
	exitProcess = func(code int) { calls.exits = append(calls.exits, code) }
	t.Cleanup(func() { guiBuild, dialogAllowed, fatalDialog, exitProcess = prevGUI, prevAllowed, prevDialog, prevExit })
	return calls
}

func TestDetectGUIBuildIsFalseForTheTestBinary(t *testing.T) {
	if detectGUIBuild() {
		t.Error("the test binary is a console program, but detectGUIBuild reports a GUI build")
	}
}

func TestShouldShowDialog(t *testing.T) {
	for _, tc := range []struct {
		stderrValid, session0, want bool
	}{
		{false, false, true},
		{true, false, false},
		{false, true, false},
		{true, true, false},
	} {
		if got := shouldShowDialog(tc.stderrValid, tc.session0); got != tc.want {
			t.Errorf("shouldShowDialog(stderrValid=%v, session0=%v) = %v, want %v", tc.stderrValid, tc.session0, got, tc.want)
		}
	}
}

func TestDialogSuppressedWhenNotAllowed(t *testing.T) {
	calls := stubVariant(t, guiSubsystem)
	dialogAllowed = func() bool { return false }
	var stderr bytes.Buffer
	fatal(&stderr, 1, "boom")
	commandLineDialog("bad flag")
	if len(calls.dialogs) != 0 {
		t.Errorf("dialogs %q shown although not allowed", calls.dialogs)
	}
	if stderr.String() != "boom\n" || len(calls.exits) != 1 || calls.exits[0] != 1 {
		t.Errorf("stderr %q exits %v, want the message and exit 1", stderr.String(), calls.exits)
	}
}

func TestDialogNoticesAreCapped(t *testing.T) {
	var notices []string
	for i := 1; i <= 7; i++ {
		notices = append(notices, "notice "+string(rune('0'+i)))
	}
	if got := dialogNotices(notices[:5]); strings.Join(got, "|") != strings.Join(notices[:5], "|") {
		t.Errorf("five notices: got %q", got)
	}
	got := dialogNotices(notices)
	want := append(append([]string(nil), notices[:5]...), "另有 2 則，詳見記錄檔")
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("seven notices: got %q, want %q", got, want)
	}
	calls := stubVariant(t, guiSubsystem)
	fatal(io.Discard, 1, "msg", notices...)
	if len(calls.dialogs) != 1 || calls.dialogs[0] != "msg\n"+strings.Join(want, "\n") {
		t.Errorf("dialog %q", calls.dialogs)
	}
}

func TestLastOutputLine(t *testing.T) {
	for in, want := range map[string]string{
		"":                        "",
		"未設定 nrfutil：x\n":         "未設定 nrfutil：x",
		"warn\n未設定 nrfutil：y\r\n": "未設定 nrfutil：y",
	} {
		if got := lastOutputLine(in); got != want {
			t.Errorf("lastOutputLine(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCommandLineDialogOnlyInTheGUIBuild(t *testing.T) {
	for _, variant := range []string{guiSubsystem, "console"} {
		calls := stubVariant(t, variant)
		commandLineDialog("用法錯誤：-check、-set-nrfutil 不能同時使用")
		want := ""
		if variant == guiSubsystem {
			want = "用法錯誤：-check、-set-nrfutil 不能同時使用\n" + guiUseConsoleBuild
		}
		if got := strings.Join(calls.dialogs, "|"); got != want {
			t.Errorf("%s: dialogs %q, want %q", variant, got, want)
		}
	}
}

func closedSession() *browserSession {
	s := &browserSession{done: make(chan struct{})}
	close(s.done)
	return s
}

func TestServeWindow(t *testing.T) {
	notices := []string{"上次有一筆燒錄沒有得到結果：A"}
	type failure struct {
		code    int
		message string
		notices []string
	}
	run := func(gui bool, served bool, problem string, stopCode int) (int, []failure) {
		a := newApp("nrfutil", nil, true, "")
		a.notices = notices
		a.pageServed.Store(served)
		var failures []failure
		session := closedSession()
		code := serveWindow(a, gui,
			func() (*browserSession, string) {
				if problem != "" {
					return nil, problem
				}
				return session, ""
			},
			func(*browserSession) int { return stopCode },
			func(code int, message string, n ...string) { failures = append(failures, failure{code, message, n}) })
		return code, failures
	}

	code, failures := run(true, false, "", 0)
	if code != 1 || len(failures) != 1 || failures[0].message != guiStaleWindowNotice || strings.Join(failures[0].notices, "|") != notices[0] {
		t.Errorf("window ended before the page: code %d failures %+v", code, failures)
	}
	code, failures = run(true, false, guiNoBrowserMessage, 0)
	if code != 1 || len(failures) != 1 || failures[0].message != guiNoBrowserMessage || strings.Join(failures[0].notices, "|") != notices[0] {
		t.Errorf("launch problem: code %d failures %+v", code, failures)
	}
	for _, tc := range []struct {
		name   string
		gui    bool
		served bool
		stop   int
	}{
		{"page served", true, true, 0},
		{"console build", false, false, 0},
		{"stop failed", true, false, 1},
	} {
		if code, failures := run(tc.gui, tc.served, "", tc.stop); code != tc.stop || len(failures) != 0 {
			t.Errorf("%s: code %d failures %+v, want %d and none", tc.name, code, failures, tc.stop)
		}
	}
}

func readSingleRunLog(t *testing.T, stateDir string) string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(stateDir, "logs"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("want one run log in %s, got %v (%v)", stateDir, entries, err)
	}
	content, err := os.ReadFile(filepath.Join(stateDir, "logs", entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestFatalReachesTheRunLogAndTheDialogOnlyInTheGUIBuild(t *testing.T) {
	const message = "127.0.0.1:17832 已被佔用"
	for _, tc := range []struct {
		variant    string
		wantDialog bool
	}{
		{guiSubsystem, true},
		{"console", false},
	} {
		t.Run(tc.variant, func(t *testing.T) {
			calls := stubVariant(t, tc.variant)
			stateDir := t.TempDir()
			t.Setenv("NRF_FACTORY_STATE_DIR", stateDir)
			// A GUI build's stdout and stderr are invalid handles.
			logs := setupRunLog(failingWriter{}, failingWriter{}, time.Now(), os.Getpid())
			defer logs.close()

			fatal(logs.stderr, 2, message)

			if len(calls.exits) != 1 || calls.exits[0] != 2 {
				t.Errorf("exit codes = %v, want [2]", calls.exits)
			}
			if tc.wantDialog {
				if len(calls.dialogs) != 1 || calls.dialogs[0] != message {
					t.Errorf("dialogs = %q, want [%q]", calls.dialogs, message)
				}
			} else if len(calls.dialogs) != 0 {
				t.Errorf("console build showed dialogs %q", calls.dialogs)
			}
			if content := readSingleRunLog(t, stateDir); !strings.Contains(content, message+"\n") {
				t.Errorf("run log does not carry %q:\n%s", message, content)
			}
		})
	}
}

func TestGUIBuildWithoutABrowserReportsInsteadOfOpeningATab(t *testing.T) {
	prev := browserFinder
	browserFinder = func() (string, bool) { return "", false }
	t.Cleanup(func() { browserFinder = prev })

	var out bytes.Buffer
	session, problem := launchWindow("http://127.0.0.1:0", false, true, &out)
	if session != nil {
		t.Fatal("launchWindow returned a session without a browser")
	}
	if problem != guiNoBrowserMessage {
		t.Errorf("problem = %q, want %q", problem, guiNoBrowserMessage)
	}
	if strings.Contains(out.String(), "一般分頁") {
		t.Errorf("GUI build reports falling back to a tab:\n%s", out.String())
	}
}

func TestGUIBuildReportsWhyTheWindowCouldNotOpen(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		browser string
		profile string
	}{
		// A regular file in the path makes MkdirAll fail on every OS.
		{"profile directory", filepath.Join(t.TempDir(), "browser"), filepath.Join(blocker, "profile")},
		{"browser launch", filepath.Join(t.TempDir(), "missing-browser"), t.TempDir()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prev := browserFinder
			browserFinder = func() (string, bool) { return tc.browser, true }
			t.Cleanup(func() { browserFinder = prev })
			t.Setenv("NRF_FACTORY_PROFILE", tc.profile)

			var out bytes.Buffer
			session, problem := launchWindow("http://127.0.0.1:0", false, true, &out)
			if session != nil {
				t.Fatal("launchWindow returned a session for a failed launch")
			}
			if !strings.HasPrefix(problem, guiWindowFailedPrefix) || len(problem) == len(guiWindowFailedPrefix) {
				t.Errorf("problem = %q, want %q followed by the reason", problem, guiWindowFailedPrefix)
			}
			if strings.ContainsAny(problem, "\r\n") {
				t.Errorf("problem %q is not log-safe", problem)
			}
		})
	}
}

func TestStartupStopHintPerBuild(t *testing.T) {
	for _, gui := range []bool{true, false} {
		var out bytes.Buffer
		session, problem := launchWindow("http://127.0.0.1:0", true, gui, &out)
		if session != nil || problem != "" {
			t.Fatalf("gui=%v: launchWindow = %v, %q; want no session and no problem", gui, session, problem)
		}
		if got := strings.Contains(out.String(), guiNoBrowserWarning+"\n"); got != gui {
			t.Errorf("gui=%v: warning present = %v; output:\n%s", gui, got, out.String())
		}
		if got := strings.Contains(out.String(), "Ctrl+C"); got == gui {
			t.Errorf("gui=%v: Ctrl+C hint present = %v; output:\n%s", gui, got, out.String())
		}
	}

	t.Run("app window", func(t *testing.T) {
		for _, tc := range []struct {
			gui  bool
			want string
		}{
			{true, guiStopHint + "\n"},
			{false, "關閉 app 視窗或按 Ctrl+C 即停止 nRF Factory\n"},
		} {
			fakeBrowser(t, "exit 0")
			var out bytes.Buffer
			session, problem := launchWindow("http://127.0.0.1:0", false, tc.gui, &out)
			if session == nil || problem != "" {
				t.Fatalf("gui=%v: launchWindow = %v, %q", tc.gui, session, problem)
			}
			<-session.done
			if out.String() != tc.want {
				t.Errorf("gui=%v: output %q, want %q", tc.gui, out.String(), tc.want)
			}
		}
	})
}

func TestFatalAddsTheScannedNoticesOnlyToTheGUIDialog(t *testing.T) {
	notices := []string{"上次有一筆燒錄沒有得到結果：A", "上次有一筆燒錄沒有得到結果：B"}
	for _, variant := range []string{guiSubsystem, "console"} {
		calls := stubVariant(t, variant)
		var stderr bytes.Buffer
		fatal(&stderr, 1, guiNoBrowserMessage, notices...)

		if stderr.String() != guiNoBrowserMessage+"\n" {
			t.Errorf("%s: stderr %q, want only the message", variant, stderr.String())
		}
		want := []string(nil)
		if variant == guiSubsystem {
			want = []string{guiNoBrowserMessage + "\n" + notices[0] + "\n" + notices[1]}
		}
		if strings.Join(calls.dialogs, "|") != strings.Join(want, "|") {
			t.Errorf("%s: dialogs %q, want %q", variant, calls.dialogs, want)
		}
	}
}

func TestFlagErrorExitKeepsExitOnErrorCodes(t *testing.T) {
	unknown := errors.New("flag provided but not defined: -nosuch")
	for _, tc := range []struct {
		variant    string
		err        error
		wantCode   int
		wantDialog string
	}{
		{guiSubsystem, flag.ErrHelp, 0, ""},
		{guiSubsystem, unknown, 2, unknown.Error() + "\n" + guiUseConsoleBuild},
		{"console", flag.ErrHelp, 0, ""},
		{"console", unknown, 2, ""},
	} {
		calls := stubVariant(t, tc.variant)
		if code := flagErrorExit(tc.err); code != tc.wantCode {
			t.Errorf("%s %v: code %d, want %d", tc.variant, tc.err, code, tc.wantCode)
		}
		if got := strings.Join(calls.dialogs, "|"); got != tc.wantDialog {
			t.Errorf("%s %v: dialogs %q, want %q", tc.variant, tc.err, got, tc.wantDialog)
		}
	}
}

func TestClosedBeforePageLoad(t *testing.T) {
	start := func(t *testing.T, script string) *browserSession {
		t.Helper()
		fakeBrowser(t, script)
		session, err := startAppWindow("http://127.0.0.1:0")
		if err != nil {
			t.Fatalf("startAppWindow for the fake browser: %v", err)
		}
		return session
	}
	waitDone := func(t *testing.T, s *browserSession) {
		t.Helper()
		select {
		case <-s.done:
		case <-time.After(5 * time.Second):
			t.Fatal("fake browser did not exit")
		}
	}

	t.Run("window ended on its own before the page", func(t *testing.T) {
		s := start(t, "exit 0")
		waitDone(t, s)
		a := newApp("nrfutil", nil, true, "")
		if !closedBeforePageLoad(true, s, a) {
			t.Error("GUI build: want true")
		}
		if closedBeforePageLoad(false, s, a) {
			t.Error("console build: want false")
		}
		a.pageServed.Store(true)
		if closedBeforePageLoad(true, s, a) {
			t.Error("page served: want false")
		}
	})

	t.Run("window killed by the stop path", func(t *testing.T) {
		s := start(t, "exec sleep 30")
		s.kill()
		waitDone(t, s)
		if closedBeforePageLoad(true, s, newApp("nrfutil", nil, true, "")) {
			t.Error("killed session: want false")
		}
	})

	t.Run("no window", func(t *testing.T) {
		if closedBeforePageLoad(true, nil, newApp("nrfutil", nil, true, "")) {
			t.Error("nil session: want false")
		}
	})
}

func TestIndexMarksThePageServed(t *testing.T) {
	a := newApp("nrfutil", nil, true, "")
	if a.pageServed.Load() {
		t.Fatal("pageServed set before any request")
	}
	get := func(path string) {
		a.routes().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}
	for _, path := range []string{"/api/state", "/missing"} {
		get(path)
		if a.pageServed.Load() {
			t.Fatalf("GET %s set pageServed", path)
		}
	}
	get("/")
	if !a.pageServed.Load() {
		t.Error("GET / did not set pageServed")
	}
}
