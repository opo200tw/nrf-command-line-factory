package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxUploadBytes  = 64 << 20
	toolUploadBytes = 128 << 20
	flashTimeout    = 5 * time.Minute
	// killWaitDelay bounds how long a killed nrfutil may hold its output pipe.
	killWaitDelay = 3 * time.Second
	// abortGrace is how long a forced stop waits for the aborted handler to
	// reap nrfutil and delete the temporary firmware before the process exits.
	abortGrace = 10 * time.Second
	// shutdownWaitLimit is how long a normal stop waits for a running operation.
	// It is longer than every handler's own timeout, so the handler's deadline
	// always fires first; it only guards against a handler that never returns.
	// The nRF Util install is not covered: a stop aborts it without waiting.
	shutdownWaitLimit = flashTimeout + time.Minute
	// staleFirmwareAge is the age past which a leftover temporary firmware file
	// cannot belong to a running flash, since every flash is bounded by flashTimeout.
	staleFirmwareAge = flashTimeout + time.Minute
	// consoleCloseDeadline is how long Windows lets the process run after a
	// console close; it ended the process 5.2 to 5.6 s later (measured on
	// Windows 11, 2026-12-01) and cannot be extended.
	consoleCloseDeadline = 5 * time.Second
	closeShutdownLimit   = time.Second
	// closeGrace plus closeShutdownLimit must stay under consoleCloseDeadline.
	closeGrace = 3 * time.Second
)

const (
	stopRequestNotice     = "收到結束要求，仍在等待進行中的作業完成；要強制停止請按 Ctrl+C"
	closeUnconfirmedEvent = "程式即將被系統結束，這一筆燒錄的結果未確認：nrfutil 可能仍在寫入，請重新啟動程式後重新燒錄這一片確認"
	closeRetryWaitEvent   = "程式即將被系統結束，這一筆燒錄的結果未確認：前一次嘗試失敗、正在等待重試，請重新啟動程式後重新燒錄這一片確認"
	closeExitNotice       = "燒錄尚未完成，程式先行結束；下次啟動時會提示重新燒錄確認"
	closeOperationNotice  = "作業尚未完成，程式先行結束"
	closeNoWriteMessage   = "程式即將被系統結束，這一筆沒有開始寫入，目標沒有被改動；請重新啟動程式後再燒錄"
)

var errNoWriteBeforeClose = errors.New(closeNoWriteMessage)

const (
	devModeNotice         = "開發者模式：非生產設定"
	ignoredNRFUtilPath    = "已忽略 NRFUTIL_PATH（需 -dev）"
	ignoredNRFUtilHome    = "已忽略 NRFUTIL_HOME（需 -dev）"
	toolUploadDevOnlyText = "上傳 nrfutil 只在開發者模式（-dev）開放"

	nrfutilNotFoundText      = "找不到 nrfutil"
	nrfutilNoDeviceText      = "缺少 nrfutil device 命令"
	nrfutilCannotRunText     = "nrfutil 無法執行（可能被 Windows 或防毒軟體擋下，或工站剛開機仍在掃描），請重新啟動程式；仍然如此請聯絡工程人員"
	nrfutilReplacedText      = "nrfutil 已被更換（雜湊不符），請工程師重新設定"
	nrfutilConfigInvalidText = "nrfutil 設定檔無法讀取，請工程師重新設定"
	nrfutilUnavailableText   = "找不到 nrfutil，請聯絡工程人員"
	pinnedMissingText        = "設定的 nrfutil 不存在，已改用內附的 nrfutil"
	pinnedMissingPathText    = "設定的 nrfutil 不存在，已改用 PATH 上的 nrfutil"
	pinnedMissingBlockText   = "設定的 nrfutil 不存在"
	configDirUnavailableText = "無法取得設定目錄，本次執行不採用釘選的 nrfutil："
	pathNotAdoptedText       = "PATH 上有 nrfutil，但正式模式不採用；請以 -set-nrfutil 設定，或加 -dev"
)

const (
	toolSourcePinned  = "pinned"
	toolSourceBundled = "bundled"
	toolSourceEnv     = "env"
	toolSourceUpload  = "upload"
	toolSourcePath    = "path"
)

// Build metadata, injected via
// -ldflags "-X main.version=... -X main.commit=... -X main.date=...".
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

// bundledNRFUtilSHA256 and the two package hashes are set by make dist; empty
// marks a development build, which accepts the bundled files without checking them.
var (
	bundledNRFUtilSHA256       string
	bundledCorePackageSHA256   string
	bundledDevicePackageSHA256 string
)

// After nrfutil is force-stopped the J-Link probe drops off USB and
// re-enumerates on its own; the measured gap was up to about 4 seconds.
// program() waits up to jlinkSettleWait for it to come back when the list
// finds no J-Link, re-listing every jlinkSettlePoll. They are vars, not
// consts, so tests can shorten them.
var (
	jlinkSettleWait = 6 * time.Second
	jlinkSettlePoll = 500 * time.Millisecond
	// After a forced stop the probe still lists but cannot be opened for about
	// 5 seconds (measured), then drops off the list for up to about 4 seconds;
	// a var so tests can shorten it.
	jlinkOpenRetryWait = 15 * time.Second
)

const programOutputTail = 64 << 10

// testedDeviceVersion is the nrfutil-device version the program installs and
// requires. A version change moves this constant, the device entries in
// 3rd/MANIFEST.json and the device package files in 3rd/ together (design 6.9);
// a test fails when the constant and the manifest disagree.
const testedDeviceVersion = "2.19.4"

var probeOpenFailures = []string{
	"cannot connect to the probe/programmer",
	"no emulator with connection info",
}

//go:embed web/index.html
var webFiles embed.FS

type commandRunner func(context.Context, string, []string, io.Writer) error

type app struct {
	mu sync.Mutex
	// projects always holds at least one entry; the implicit default project
	// (empty id and name) stands in when no project profile is loaded.
	projects        []projectCounts
	projectWarnings []string
	// devMode and toolWarnings are set once before the server starts and never
	// change, so handleTool reads devMode without a.mu and snapshots share the
	// toolWarnings slice without copying it.
	devMode      bool
	toolWarnings []string
	// busy is the single, app-wide mutual exclusion flag: there is one J-Link,
	// so it is shared by every project.
	busy bool
	// Handlers release twice (normal path, then a deferred guard), so a release must match busyGen or it frees a later holder.
	busyGen     uint64
	command     string
	run         commandRunner
	probe       func(string) toolStatus
	toolReady   bool
	toolMessage string
	toolMissing bool
	toolSource  string
	toolProbe   toolStatus
	// toolBlock is the fail-closed message for a pinned nrfutil that no longer
	// matches, a config that cannot be read, or production mode with no nrfutil
	// it may adopt. While it is set no nrfutil may run; only a developer-mode
	// upload clears it.
	toolBlock    string
	toolRejected string
	// installBlock is the install state's message while it is not ready:
	// checking, installing, failed or version mismatch. It refuses nrfutil
	// like toolBlock but keeps the adopted command. Only production sets it.
	installBlock  string
	installCancel context.CancelFunc
	installDone   chan struct{}
	// installTrace is kept apart from notices, which only report unconfirmed
	// flashes from an earlier run.
	installTrace []traceLine
	// env is the zero value, which no nrfutil run accepts, until the install
	// flow is ready; developer mode sets the pass-through value at start.
	env nrfutilEnv
	// stopping is set once shutdown begins; no new operation may start after.
	stopping bool
	// writesHalted is closed once a stop with a system deadline begins: from
	// then on no flash may start changing the target.
	writesHalted   chan struct{}
	haltWritesOnce sync.Once
	// retryWaiting spans everything between a failed program attempt and the
	// next one, the device list and re-enumeration wait included.
	retryWaiting atomic.Bool
	// opCtx is the parent of every nrfutil run. abortOps cancels it, which
	// kills the running nrfutil process tree; main does that on a forced stop.
	opCtx    context.Context
	abortOps context.CancelFunc
	// toolDir and uploadedTool hold only uploads; command may point at
	// NRFUTIL_PATH or the bundled tool, which must never be deleted.
	toolDir      string
	uploadedTool string
	runLog       io.Writer
	console      io.Writer
	// inflightDir is empty when unconfirmed-flash markers are off, as in tests.
	inflightDir string
	held        *markerHold
	notices     []string
	flashStream *eventWriter
	pageServed  atomic.Bool
	// Holds the ledger directory lock for the life of the process.
	serials *serialBook
}

// toolStatus is what a preflight probe reports.
type toolStatus struct {
	ready         bool
	message       string
	path          string
	coreVersion   string
	deviceVersion string
	jLinkReady    bool
	jLinkDetail   string
	jLinkExe      string
}

// nrfutilMissing reports that no nrfutil executable was found at all; probeNRFUtil
// leaves path empty only when the lookup fails.
func (s toolStatus) nrfutilMissing() bool {
	return !s.ready && s.path == ""
}

// projectCounts is one project with its own L / R success counters.
type projectCounts struct {
	project
	leftCount  int
	rightCount int
	// versionStalled is shared by every copy so a timeout seen by one request
	// stops version matching for the project until the program restarts.
	versionStalled *atomic.Bool
}

type projectState struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	LeftCount        int            `json:"leftCount"`
	RightCount       int            `json:"rightCount"`
	SideDetection    bool           `json:"sideDetection"`
	VersionDetection bool           `json:"versionDetection"`
	Erase            string         `json:"erase"`
	Serials          *serialSummary `json:"serials,omitempty"`
}

type snapshot struct {
	// LeftCount and RightCount are the totals across every project.
	LeftCount       int            `json:"leftCount"`
	RightCount      int            `json:"rightCount"`
	Projects        []projectState `json:"projects"`
	ProjectWarnings []string       `json:"projectWarnings,omitempty"`
	ToolWarnings    []string       `json:"toolWarnings,omitempty"`
	DevMode         bool           `json:"devMode"`
	Notices         []string       `json:"notices,omitempty"`
	Busy            bool           `json:"busy"`
	ToolReady       bool           `json:"toolReady"`
	ToolMessage     string         `json:"toolMessage"`
	// ToolPending is set only while nRF Util is checked or installed, so the
	// page can show that wait neutrally instead of as a failure.
	ToolPending  bool        `json:"toolPending,omitempty"`
	InstallTrace []traceLine `json:"installTrace,omitempty"`
	ToolMissing  bool        `json:"toolMissing,omitempty"`
	ToolSource   string      `json:"toolSource,omitempty"`
	ToolBlocked  bool        `json:"toolBlocked,omitempty"`
	Command      string      `json:"command"`
	Version      string      `json:"version"`
}

type apiEvent struct {
	Level   string    `json:"level"`
	Message string    `json:"message"`
	Done    bool      `json:"done,omitempty"`
	Success bool      `json:"success,omitempty"`
	State   *snapshot `json:"state,omitempty"`
}

func newApp(command string, run commandRunner, ready bool, message string) *app {
	opCtx, abortOps := context.WithCancel(context.Background())
	a := &app{
		projects:     []projectCounts{{versionStalled: new(atomic.Bool)}},
		command:      command,
		run:          run,
		toolReady:    ready,
		toolMessage:  message,
		writesHalted: make(chan struct{}),
		opCtx:        opCtx,
		abortOps:     abortOps,
		runLog:       io.Discard,
		console:      os.Stdout,
		held:         &markerHold{period: failedMarkerHold},
	}
	a.probe = func(command string) toolStatus { return preflight(a.currentEnv(), command) }
	if run == nil {
		a.run = a.execNRFUtil
	}
	return a
}

// setProjects installs the loaded projects with their counters at zero. An
// empty list keeps the implicit default project as it is.
func (a *app) setProjects(projects []project, warnings []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.projectWarnings = append([]string(nil), warnings...)
	if len(projects) == 0 {
		return
	}
	a.projects = make([]projectCounts, len(projects))
	for i, p := range projects {
		a.projects[i] = projectCounts{project: p, versionStalled: new(atomic.Bool)}
	}
}

func (a *app) findProjectLocked(id string) (int, bool) {
	for i := range a.projects {
		if a.projects[i].id == id {
			return i, true
		}
	}
	return 0, false
}

// The id may be omitted only while there is a single project; otherwise the
// request could land on the wrong project's side rules. A project with
// device-identity settings always needs the id, so a request that did not
// name it cannot allocate a serial or write an identity record.
func (a *app) lookupProject(id string) (projectCounts, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if id == "" {
		if len(a.projects) != 1 {
			return projectCounts{}, "請指定專案"
		}
		if a.projects[0].identity != nil {
			return projectCounts{}, "請指定專案：此專案有裝置識別設定"
		}
		return a.projects[0], ""
	}
	i, ok := a.findProjectLocked(id)
	if !ok {
		return projectCounts{}, "未知的專案"
	}
	return a.projects[i], ""
}

// opContext bounds one nrfutil operation. It is detached from the HTTP request
// on purpose (a browser disconnect must not interrupt a hardware write) and
// hangs off opCtx so a forced stop can still end it.
func (a *app) opContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(a.opCtx, timeout)
}

// abortOperations ends whatever nrfutil operation is running. The target may be
// left partly written, so only the forced-stop path calls it.
func (a *app) abortOperations() {
	a.abortOps()
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", a.handleIndex)
	mux.HandleFunc("/api/state", a.handleState)
	mux.HandleFunc("/api/reset", a.handleReset)
	mux.HandleFunc("/api/flash", a.handleFlash)
	mux.HandleFunc("/api/inspect", a.handleInspect)
	mux.HandleFunc("/api/tool", a.handleTool)
	mux.HandleFunc("/api/detect", a.handleDetect)
	mux.HandleFunc("/api/serial-start", a.handleSerialStart)
	mux.HandleFunc("/api/serial-pairing", a.handleSerialPairing)
	mux.HandleFunc("/api/rework-start", a.handleReworkStart)
	mux.HandleFunc("/api/rework-cancel", a.handleReworkCancel)
	mux.HandleFunc("/api/serial-abandon", a.handleSerialAbandon)
	return mux
}

func (a *app) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	page, err := webFiles.ReadFile("web/index.html")
	if err != nil {
		http.Error(w, "UI asset unavailable", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	a.pageServed.Store(true)
	_, _ = w.Write(page)
}

func (a *app) handleState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, stateResponse{
		snapshot:            a.currentSnapshot(),
		FlashTimeoutSeconds: int(flashTimeout / time.Second),
	})
}

type stateResponse struct {
	snapshot
	FlashTimeoutSeconds int `json:"flashTimeoutSeconds"`
}

func (a *app) handleReset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	// A form that fails to parse must not fall back to resetting every project.
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	err := r.ParseMultipartForm(4096)
	if errors.Is(err, http.ErrNotMultipart) {
		err = r.ParseForm()
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}

	// An absent or empty project resets every project.
	projectID := r.FormValue("project")

	a.mu.Lock()
	if a.busy {
		a.mu.Unlock()
		writeError(w, http.StatusConflict, "燒錄進行中，無法清除計數")
		return
	}
	if projectID == "" {
		for i := range a.projects {
			a.projects[i].leftCount = 0
			a.projects[i].rightCount = 0
		}
	} else {
		i, ok := a.findProjectLocked(projectID)
		if !ok {
			a.mu.Unlock()
			writeError(w, http.StatusBadRequest, "未知的專案")
			return
		}
		a.projects[i].leftCount = 0
		a.projects[i].rightCount = 0
	}
	a.mu.Unlock()

	writeJSON(w, http.StatusOK, a.currentSnapshot())
}

func (a *app) handleFlash(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if a.isBusy() {
		writeError(w, http.StatusConflict, a.refusalMessage("已有燒錄工作進行中"))
		return
	}
	if message := a.toolBlockMessage(); message != "" {
		writeError(w, http.StatusConflict, message)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		writeError(w, http.StatusBadRequest, "韌體上傳失敗或檔案過大")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	side := strings.ToUpper(strings.TrimSpace(r.FormValue("side")))
	if side != "L" && side != "R" {
		writeError(w, http.StatusBadRequest, "請選擇 L 或 R")
		return
	}

	target, problem := a.lookupProject(r.FormValue("project"))
	if problem != "" {
		writeError(w, http.StatusBadRequest, problem)
		return
	}

	firmware, header, err := r.FormFile("firmware")
	if err != nil {
		writeError(w, http.StatusBadRequest, "請選擇韌體檔案")
		return
	}
	defer firmware.Close()

	displayName := safeFilename(header)
	if !strings.EqualFold(filepath.Ext(displayName), ".hex") {
		writeError(w, http.StatusBadRequest, "第一版只支援 .hex 韌體")
		return
	}

	versionMessage := ""
	if len(target.side) > 0 || len(target.version) > 0 {
		result := inspectFirmware(firmware, target.project, target.versionStalled, a.console)
		if len(target.side) > 0 {
			if result.Status != sideStatusDetected {
				writeError(w, http.StatusBadRequest, result.Message)
				return
			}
			if result.Side != side {
				writeError(w, http.StatusBadRequest, fmt.Sprintf("韌體內容判定為 %s 側，與選擇的 %s 側不符", result.Side, side))
				return
			}
		}
		switch result.VersionStatus {
		case versionStatusDetected:
			versionMessage = "韌體版本 " + result.Version
		case versionStatusUnknown, versionStatusConflict, versionStatusInvalid:
			versionMessage = "讀不到韌體版本"
		case versionStatusTimeout:
			versionMessage = "韌體版本判定逾時（樣式過慢），不影響燒錄"
		}
		if _, err := firmware.Seek(0, io.SeekStart); err != nil {
			writeError(w, http.StatusInternalServerError, "無法讀取韌體檔案")
			return
		}
	}
	if target.identity != nil {
		a.flashIdentity(w, firmware, target, side, displayName, versionMessage)
		return
	}

	temp, err := os.CreateTemp("", "nrf-factory-*.hex")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "無法建立暫存韌體")
		return
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)

	written, copyErr := io.Copy(temp, firmware)
	closeErr := temp.Close()
	if copyErr != nil || closeErr != nil {
		writeError(w, http.StatusInternalServerError, "無法儲存暫存韌體")
		return
	}
	if written == 0 {
		writeError(w, http.StatusBadRequest, "韌體檔案是空的")
		return
	}

	gen, ok := a.beginFlash()
	if !ok {
		writeError(w, http.StatusConflict, a.refusalMessage("已有燒錄工作進行中"))
		return
	}
	// finishProjectFlash clears busy on the normal path; this idempotent safety net
	// keeps a panic between here and there from wedging busy at true forever.
	defer a.clearBusy(gen)
	marker := a.markInflight(target.name, side, displayName)
	handed := false
	defer func() {
		if !handed {
			marker.release()
		}
	}()

	stream := newEventWriter(w)
	a.setActiveStream(stream)
	defer func() {
		stream.finish()
		a.setActiveStream(nil)
	}()
	a.announceFlash(stream, target, side, displayName, versionMessage)

	// Hardware writes must finish once started. a.busy prevents re-entry,
	// while the timeout still places an upper bound on the operation.
	ctx, cancel := a.opContext(flashTimeout)
	defer cancel()
	trace := &programTrace{}
	err = a.programTraced(ctx, stream, tempPath, target.eraseAll, trace)
	_ = stream.flushPending()

	success := err == nil
	state := a.finishProjectFlash(gen, target.id, side, success)
	if success {
		message := fmt.Sprintf("%s 側燒錄成功", side)
		fmt.Fprintln(a.runLog, "燒錄結果："+logSafe(message))
		marker.release()
		_ = stream.event("success", message, true, true, &state)
		return
	}

	message := flashFailureMessage(ctx, err, target.id)
	fmt.Fprintln(a.runLog, "燒錄結果："+logSafe(message))
	handed = a.endFailedFlash(marker, trace.ran)
	_ = stream.event("error", message, true, false, &state)
}

// endFailedFlash reports whether the marker went to the hold, which then owns
// its release.
func (a *app) endFailedFlash(marker *inflightMarker, wrote bool) bool {
	if !wrote {
		marker.release()
		return false
	}
	if err := a.held.hold(marker); err != nil {
		fmt.Fprintf(a.console, "無法更新未確認燒錄標記，標記照常保留：%v\n", err)
	}
	return true
}

func (a *app) announceFlash(stream *eventWriter, target projectCounts, side, displayName, versionMessage string) {
	startMessage := fmt.Sprintf("%s 側：準備燒錄 %s", side, displayName)
	if target.name != "" {
		startMessage = target.name + " · " + startMessage
	}
	fmt.Fprintln(a.runLog, "燒錄開始："+logSafe(startMessage))
	_ = stream.event("info", startMessage, false, false, nil)
	if len(target.side) > 0 {
		_ = stream.event("info", fmt.Sprintf("韌體內容判定為 %s 側", side), false, false, nil)
	}
	if versionMessage != "" {
		_ = stream.event("info", versionMessage, false, false, nil)
	}
}

func flashFailureMessage(ctx context.Context, err error, projectID string) string {
	eraseBegan := errors.As(err, new(*erasedError))
	message := "燒錄失敗：" + err.Error()
	if projectID == "" && errors.As(err, new(*protectedRegionError)) {
		message = "燒錄失敗：" + protectedNoProfileMessage
	}
	switch {
	case errors.Is(err, errNoWriteBeforeClose):
		message = closeNoWriteMessage
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		message = "燒錄逾時，已停止 nrfutil"
		if eraseBegan {
			message += erasedNotice
		}
	case errors.Is(ctx.Err(), context.Canceled):
		message = "燒錄已被強制中止，目標可能只寫入一部分，請重新燒錄"
		if eraseBegan {
			message = "燒錄已被強制中止" + erasedNotice
		}
	}
	return message
}

// markInflight never blocks a flash: without a marker the only loss is the
// reminder after a hard stop.
func (a *app) markInflight(projectName, side, firmware string) *inflightMarker {
	// A new flash means the program was still in use after a held failure, so
	// that failure was shown and no stop cut it off.
	a.held.drop()
	if a.inflightDir == "" {
		return nil
	}
	record := inflightRecord{Project: projectName, Side: side, Firmware: firmware, Started: time.Now()}
	marker, err := writeInflightMarker(a.inflightDir, record, os.Getpid())
	if err != nil {
		fmt.Fprintf(a.console, "無法寫入未確認燒錄標記，本次燒錄照常進行：%v\n", err)
		return nil
	}
	return marker
}

// handleInspect never touches busy or the stopping flag: it only reads the
// upload and never reaches nrfutil.
func (a *app) handleInspect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		writeError(w, http.StatusBadRequest, "韌體上傳失敗或檔案過大")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	target, problem := a.lookupProject(r.FormValue("project"))
	if problem != "" {
		writeError(w, http.StatusBadRequest, problem)
		return
	}

	firmware, _, err := r.FormFile("firmware")
	if err != nil {
		writeError(w, http.StatusBadRequest, "請選擇韌體檔案")
		return
	}
	defer firmware.Close()

	result := inspectFirmware(firmware, target.project, target.versionStalled, a.console)
	if target.identity == nil {
		writeJSON(w, http.StatusOK, result)
		return
	}
	if _, err := firmware.Seek(0, io.SeekStart); err != nil {
		writeError(w, http.StatusInternalServerError, "無法讀取韌體檔案")
		return
	}
	writeJSON(w, http.StatusOK, inspectResponse{result, checkSharedFile(firmware, target.identity)})
}

// handleTool accepts an uploaded nrfutil executable, stores it, points the app
// at it, and re-runs preflight so the status reflects the new tool.
func (a *app) handleTool(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !a.devMode {
		writeError(w, http.StatusForbidden, toolUploadDevOnlyText)
		return
	}
	gen, ok := a.beginFlash()
	if !ok {
		writeError(w, http.StatusConflict, a.refusalMessage("工作進行中，無法設定工具"))
		return
	}
	defer a.clearBusy(gen)

	r.Body = http.MaxBytesReader(w, r.Body, toolUploadBytes)
	if err := r.ParseMultipartForm(toolUploadBytes); err != nil {
		writeError(w, http.StatusBadRequest, "上傳失敗或檔案過大")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	file, _, err := r.FormFile("tool")
	if err != nil {
		writeError(w, http.StatusBadRequest, "請選擇 nrfutil 執行檔")
		return
	}
	defer file.Close()

	path, sum, err := a.storeUploadedTool(file)
	if errors.Is(err, errNotTool) {
		writeError(w, http.StatusBadRequest, "不是 nrfutil 執行檔")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "無法儲存 nrfutil 執行檔")
		return
	}
	if err := verifyToolFile(path, sum); err != nil {
		_ = os.Remove(path)
		writeError(w, http.StatusInternalServerError, "nrfutil 執行檔驗證失敗")
		return
	}
	adopted := false
	defer func() {
		if !adopted {
			_ = os.Remove(path)
		}
	}()

	status := a.probe(path)
	a.mu.Lock()
	previous := a.uploadedTool
	a.uploadedTool = path
	adopted = true
	a.command = path
	a.toolSource = toolSourceUpload
	a.toolBlock = ""
	a.setToolStatus(status)
	toolLine := a.toolCheckLog("工具檢查（更新）：")
	// Release busy before the snapshot is written, so the response reports the
	// idle state the server is actually in; the deferred clearBusy still covers
	// the early returns above.
	a.releaseBusyLocked(gen)
	state := a.snapshotLocked()
	a.mu.Unlock()
	fmt.Fprintln(a.runLog, toolLine)

	if previous != "" && previous != path {
		_ = os.Remove(previous)
	}
	writeJSON(w, http.StatusOK, state)
}

// detectCheck is one row of the detect panel: whether that thing is present
// plus a human-readable message.
type detectCheck struct {
	Found   bool   `json:"found"`
	Message string `json:"message"`
}

// detectResult reports the two-stage detection separately: the J-Link debug
// probe (via `nrfutil device list`) and the target MCU behind it (via
// `nrfutil device device-info`, which actually reads the chip).
type detectResult struct {
	JLink   detectCheck `json:"jlink"`
	MCU     detectCheck `json:"mcu"`
	Serials []string    `json:"serials,omitempty"`
}

// handleDetect runs two nrfutil commands (same on macOS and Windows; the
// resolved binary handles the .exe): `device list` to find the J-Link probe,
// then `device device-info` to confirm the MCU itself is connected and powered.
// J-Link and MCU presence are reported as independent checks.
func (a *app) handleDetect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if message := a.toolBlockMessage(); message != "" {
		writeError(w, http.StatusConflict, message)
		return
	}
	gen, ok := a.beginFlash()
	if !ok {
		writeError(w, http.StatusConflict, a.refusalMessage("工作進行中，無法偵測"))
		return
	}
	defer a.clearBusy(gen)

	command := a.currentCommand()
	ctx, cancel := a.opContext(30 * time.Second)
	defer cancel()

	// Stage 1: the J-Link debug probe.
	var listOut bytes.Buffer
	listArgs := []string{"device", "list", "--traits", "jlink", "--json"}
	if err := a.run(ctx, command, listArgs, &listOut); err != nil {
		detail := strings.TrimSpace(listOut.String())
		message := "無法列舉 J-Link，請確認已安裝 nrfutil device 命令"
		if detail != "" {
			message = "無法列舉 J-Link：" + detail
		}
		if stopped := detectStopMessage(ctx); stopped != "" {
			message = stopped
		}
		writeJSON(w, http.StatusOK, detectResult{
			JLink: detectCheck{Message: message},
			MCU:   detectCheck{Message: "無法偵測 MCU（需先確認 J-Link）"},
		})
		return
	}

	serials, err := parseJLinkSerials(listOut.Bytes())
	if err != nil {
		writeJSON(w, http.StatusOK, detectResult{
			JLink: detectCheck{Message: "無法解析 J-Link 清單：" + err.Error()},
			MCU:   detectCheck{Message: "無法偵測 MCU"},
		})
		return
	}

	switch len(serials) {
	case 0:
		writeJSON(w, http.StatusOK, detectResult{
			JLink: detectCheck{Message: "未偵測到 J-Link，請確認 USB 連接"},
			MCU:   detectCheck{Message: "無法偵測 MCU（需先接上 J-Link）"},
		})
		return
	case 1:
		// exactly one probe; continue to the MCU check
	default:
		writeJSON(w, http.StatusOK, detectResult{
			Serials: serials,
			JLink:   detectCheck{Message: "偵測到多個 J-Link，燒錄前請只保留一個：" + strings.Join(serials, ", ")},
			MCU:     detectCheck{Message: "無法偵測 MCU（請只保留一個 J-Link）"},
		})
		return
	}

	serial := serials[0]
	result := detectResult{
		Serials: serials,
		JLink:   detectCheck{Found: true, Message: "J-Link 已連接：" + serial},
	}

	// Stage 2: the target MCU behind the probe.
	var infoOut bytes.Buffer
	infoArgs := []string{"device", "device-info", "--serial-number", serial, "--json"}
	if err := a.run(ctx, command, infoArgs, &infoOut); err != nil {
		message := "讀不到 MCU（晶片未連接或未供電）"
		if stopped := detectStopMessage(ctx); stopped != "" {
			message = stopped
		}
		result.MCU = detectCheck{Message: message}
	} else {
		result.MCU = detectCheck{Found: true, Message: "MCU 已連接"}
	}
	writeJSON(w, http.StatusOK, result)
}

// detectStopMessage explains a detect run that failed because its context
// ended, so a timeout or a forced stop is not reported as a missing probe or
// an unpowered chip. It returns "" when the context is still live.
func detectStopMessage(ctx context.Context) string {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "偵測逾時"
	case errors.Is(ctx.Err(), context.Canceled):
		return "偵測已被強制中止"
	}
	return ""
}

var errNotTool = errors.New("not an nrfutil executable")

func toolMagics(goos string) [][]byte {
	switch goos {
	case "windows":
		return [][]byte{[]byte("MZ")}
	case "darwin":
		return [][]byte{
			{0xCF, 0xFA, 0xED, 0xFE},
			{0xCA, 0xFE, 0xBA, 0xBE},
		}
	default:
		return [][]byte{{0x7F, 'E', 'L', 'F'}}
	}
}

func hasToolMagic(head []byte, magics [][]byte) bool {
	if len(head) < 4 {
		return false
	}
	for _, magic := range magics {
		if bytes.HasPrefix(head, magic) {
			return true
		}
	}
	return false
}

func toolExt(goos string) string {
	if goos == "windows" {
		return ".exe"
	}
	return ""
}

func (a *app) ensureToolDir() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.toolDir != "" {
		return a.toolDir, nil
	}
	dir, err := os.MkdirTemp("", "nrf-factory-tool-*")
	if err != nil {
		return "", err
	}
	a.toolDir = dir
	return dir, nil
}

func (a *app) storeUploadedTool(file io.Reader) (string, [sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	head := make([]byte, 4)
	n, err := io.ReadFull(file, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", sum, err
	}
	head = head[:n]
	if !hasToolMagic(head, toolMagics(runtime.GOOS)) {
		return "", sum, errNotTool
	}

	dir, err := a.ensureToolDir()
	if err != nil {
		return "", sum, err
	}
	out, err := os.CreateTemp(dir, "nrfutil-*"+toolExt(runtime.GOOS))
	if errors.Is(err, fs.ErrNotExist) {
		// The OS temp cleaner can delete the cached directory while the app runs.
		a.mu.Lock()
		if a.toolDir == dir {
			a.toolDir = ""
		}
		a.mu.Unlock()
		if dir, err = a.ensureToolDir(); err != nil {
			return "", sum, err
		}
		out, err = os.CreateTemp(dir, "nrfutil-*"+toolExt(runtime.GOOS))
	}
	if err != nil {
		return "", sum, err
	}
	hash := sha256.New()
	_, err = io.Copy(out, io.TeeReader(io.MultiReader(bytes.NewReader(head), file), hash))
	if err == nil && runtime.GOOS != "windows" {
		err = out.Chmod(0o700)
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(out.Name())
		return "", sum, err
	}
	copy(sum[:], hash.Sum(nil))
	return out.Name(), sum, nil
}

func verifyToolFile(path string, want [sha256.Size]byte) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("tool is not a regular file")
	}
	if !ownedByCurrentUser(info) {
		return errors.New("tool is not owned by the current user")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return err
	}
	if !bytes.Equal(hash.Sum(nil), want[:]) {
		return errors.New("tool content changed after upload")
	}
	return nil
}

func (a *app) removeToolDir() {
	a.mu.Lock()
	dir := a.toolDir
	a.toolDir = ""
	a.mu.Unlock()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}

func (a *app) waitForOneJLink(ctx context.Context, command string, output io.Writer, halted <-chan struct{}) (string, error) {
	listArgs := []string{"device", "list", "--traits", "jlink", "--json"}
	listJLinks := func() ([]string, error) {
		// A fresh buffer per attempt so earlier output never leaks into the parse.
		var discovery bytes.Buffer
		if err := a.run(ctx, command, listArgs, &discovery); err != nil {
			detail := strings.TrimSpace(discovery.String())
			if detail == "" {
				return nil, fmt.Errorf("無法列舉 J-Link: %w", err)
			}
			return nil, fmt.Errorf("無法列舉 J-Link: %s", detail)
		}
		return parseJLinkSerials(discovery.Bytes())
	}
	serials, err := listJLinks()
	if err != nil {
		return "", err
	}
	if len(serials) == 0 {
		// Zero probes is a legal transient right after a forced stop: wait a
		// bounded time for the probe to re-enumerate.
		_, _ = io.WriteString(output, "找不到 J-Link，等待重新列舉…\n")
		start := time.Now()
		timer := time.NewTimer(jlinkSettlePoll)
		defer timer.Stop()
		for len(serials) == 0 {
			select {
			case <-ctx.Done():
				return "", fmt.Errorf("無法列舉 J-Link: %w", ctx.Err())
			case <-halted:
				return "", errNoWriteBeforeClose
			case <-timer.C:
			}
			serials, err = listJLinks()
			if err != nil {
				return "", err
			}
			if len(serials) == 0 && time.Since(start) >= jlinkSettleWait {
				return "", errors.New("找不到 J-Link")
			}
			timer.Reset(jlinkSettlePoll)
		}
	}
	if len(serials) > 1 {
		return "", fmt.Errorf("找到多個 J-Link，請只保留一個：%s", strings.Join(serials, ", "))
	}
	return serials[0], nil
}

type programTrace struct {
	// expect is the J-Link the pre-flash read used; a program step on any
	// other probe would write a board whose record was never read.
	expect string
	ran    bool
	serial string
	// An error from onRun ends the flash before the program step runs.
	onRun func() error
}

var errJLinkChanged = errors.New("J-Link 與燒錄前讀取時不同；請確認只接著一顆 J-Link 後重試")

func (a *app) program(ctx context.Context, output io.Writer, firmwarePath string, eraseAll bool) error {
	return a.programTraced(ctx, output, firmwarePath, eraseAll, &programTrace{})
}

func (a *app) programTraced(ctx context.Context, output io.Writer, firmwarePath string, eraseAll bool, trace *programTrace) error {
	command := a.currentCommand()
	defer a.retryWaiting.Store(false)

	// Once any device program has run, however it failed, a halt no longer
	// stops this flash: we cannot be sure that attempt left the target
	// untouched, so the flash goes on and an unfinished one stays unconfirmed.
	halted := a.writesHalted

	// Once an eraseAll attempt ends other than by failing to open the probe or
	// being refused for readback protection, every failure is reported as
	// erasedError so the operator is told the target no longer holds complete
	// firmware.
	//
	// eraseAll erases through CTRL-AP with no reset first: after an aborted
	// write, a standalone erase --all timed out waiting for RRAMC.READY in 9 of
	// 38 runs, while this mode succeeded in 20 of 20 (measured 2026-12-01 on
	// macOS with an nRF54L target). That it also lifts readback protection is a
	// product decision.
	options := "chip_erase_mode=ERASE_RANGES_TOUCHED_BY_FIRMWARE,verify=VERIFY_READ,reset=RESET_SYSTEM"
	if eraseAll {
		options = "chip_erase_mode=ERASE_CTRL_AP,verify=VERIFY_READ,reset=RESET_SYSTEM"
	}
	var openFailedSince time.Time
	var shownSerial string
	announced := false
	for {
		serial, err := a.waitForOneJLink(ctx, command, output, halted)
		if err != nil {
			return err
		}
		select {
		case <-halted:
			return errNoWriteBeforeClose
		default:
		}
		if trace.expect != "" && serial != trace.expect {
			return fmt.Errorf("%w（燒錄前讀取用 %s，現在是 %s）", errJLinkChanged, trace.expect, serial)
		}
		if serial != shownSerial {
			_, _ = fmt.Fprintf(output, "J-Link %s\n", serial)
			shownSerial = serial
		}
		if eraseAll && !announced {
			_, _ = io.WriteString(output, "整片抹除…\n")
			announced = true
		}
		args := []string{
			"device", "program",
			"--serial-number", serial,
			"--firmware", firmwarePath,
			"--options", options,
		}
		retrying := !openFailedSince.IsZero()
		var tail tailBuffer
		stepOutput := io.MultiWriter(&tail, output)
		if retrying {
			stepOutput = &tail
		}
		if trace.onRun != nil {
			if err := trace.onRun(); err != nil {
				return err
			}
			// onRun saves a file, long enough for a close to arrive after
			// the check above (runStop: a write began 112 to 126 ms after one).
			select {
			case <-halted:
				return errNoWriteBeforeClose
			default:
			}
		}
		trace.ran = true
		trace.serial = serial
		a.retryWaiting.Store(false)
		err = a.run(ctx, command, args, stepOutput)
		halted = nil
		showHeld := func() {
			if retrying {
				_, _ = output.Write(tail.buf)
			}
		}
		if err == nil {
			showHeld()
			return nil
		}
		if ctx.Err() != nil || !probeOpenFailed(tail.buf) {
			showHeld()
			err = fmt.Errorf("nrfutil program: %w", err)
			if ctx.Err() == nil && readbackProtected(tail.buf) {
				return &readbackProtectedError{err: err}
			}
			if eraseAll {
				return &erasedError{err: err}
			}
			if ctx.Err() == nil && strings.Contains(strings.ToLower(string(tail.buf)), "is in a protected") {
				return &protectedRegionError{err: err}
			}
			return err
		}
		if !retrying {
			openFailedSince = time.Now()
			_, _ = io.WriteString(output, "J-Link 尚未就緒，等待後重試…\n")
		} else if time.Since(openFailedSince) >= jlinkOpenRetryWait {
			showHeld()
			return &probeOpenError{err: err}
		}
		a.retryWaiting.Store(true)
		timer := time.NewTimer(jlinkSettlePoll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("nrfutil program: %w", ctx.Err())
		case <-timer.C:
		}
	}
}

type protectedRegionError struct{ err error }

func (e *protectedRegionError) Error() string {
	return "目標的開機區受保護，需要整片抹除：請在專案設定檔把 erase 設為 all 後重新燒錄"
}

func (e *protectedRegionError) Unwrap() error { return e.err }

type readbackProtectedError struct{ err error }

func (e *readbackProtectedError) Error() string {
	return "目標已啟用讀取保護，無法抹除或燒錄：請由工程人員執行 nrfutil device recover 解除後再燒錄（recover 會清除晶片上所有內容）"
}

func (e *readbackProtectedError) Unwrap() error { return e.err }

const protectedNoProfileMessage = "目標的開機區受保護，需要整片抹除：請建立專案設定檔並把 erase 設為 all 後重新燒錄"

const erasedNotice = "；目標已開始整片抹除，目前沒有完整的韌體，請重新燒錄；重燒若仍失敗，可能需要由工程人員執行 nrfutil device recover"

type erasedError struct{ err error }

func (e *erasedError) Error() string { return e.err.Error() + erasedNotice }

func (e *erasedError) Unwrap() error { return e.err }

// A retry runs the same program step an operator would rerun by hand, so it
// stays safe even if nrfutil prints one of these after a write has started.
// Treating an eraseAll attempt that ends with these phrases as not having
// begun the erase is a deliberate trade-off. On hardware (2026-12-01) a probe
// that lost power mid-write, or 1.2 to 2.5 s into a CTRL-AP erase, made
// nrfutil report a DebugPort register write failure and a J-Link DLL error,
// not these phrases. The first few hundred milliseconds were not measured.
func probeOpenFailed(output []byte) bool {
	text := strings.ToLower(string(output))
	for _, phrase := range probeOpenFailures {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}

// Phrases from nrfutil device output (version per README), measured 2026-12-01.
func readbackProtected(output []byte) bool {
	text := strings.ToLower(string(output))
	for _, phrase := range []string{"notavailablebecauseprotection", "ap-protect might be enabled", "readback protection enabled"} {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}

type probeOpenError struct {
	err error
}

func (e *probeOpenError) Error() string {
	return "J-Link 無法連線，請確認連接後再試一次"
}

func (e *probeOpenError) Unwrap() error {
	return e.err
}

type tailBuffer struct {
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - programOutputTail; over > 0 {
		t.buf = t.buf[:copy(t.buf, t.buf[over:])]
	}
	return len(p), nil
}

func (a *app) beginFlash() (uint64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.busy || a.stopping {
		return 0, false
	}
	a.busyGen++
	a.busy = true
	return a.busyGen, true
}

// stopAccepting refuses every operation that has not started yet. runStop calls
// it when shutdown begins, so a request still uploading at that moment cannot
// start nrfutil after runStop has already decided nothing is running.
func (a *app) stopAccepting() {
	a.mu.Lock()
	a.stopping = true
	a.mu.Unlock()
}

func (a *app) haltNewWrites() {
	a.haltWritesOnce.Do(func() { close(a.writesHalted) })
}

// finishProjectFlash credits a success to the given project's side and
// releases busy.
func (a *app) finishProjectFlash(gen uint64, projectID, side string, success bool) snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	if success {
		if i, ok := a.findProjectLocked(projectID); ok {
			if side == "L" {
				a.projects[i].leftCount++
			} else {
				a.projects[i].rightCount++
			}
		}
	}
	a.releaseBusyLocked(gen)
	return a.snapshotLocked()
}

func (a *app) setActiveStream(stream *eventWriter) {
	a.mu.Lock()
	a.flashStream = stream
	a.mu.Unlock()
}

func (a *app) activeStream() *eventWriter {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.flashStream
}

func (a *app) isBusy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.busy
}

const stoppingRefusedText = "程式正在結束，這一筆沒有開始；請重新啟動程式後再操作"

func (a *app) refusalMessage(busyMessage string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopping {
		return stoppingRefusedText
	}
	return busyMessage
}

func (a *app) clearBusy(gen uint64) {
	a.mu.Lock()
	a.releaseBusyLocked(gen)
	a.mu.Unlock()
}

func (a *app) releaseBusyLocked(gen uint64) {
	if a.busyGen == gen {
		a.busy = false
	}
}

// setToolStatus records a preflight result. Callers hold a.mu once the server
// is running.
func (a *app) setToolStatus(status toolStatus) {
	a.toolReady = status.ready
	a.toolMessage = status.message
	a.toolProbe = status
	a.toolMissing = status.nrfutilMissing() && a.toolBlock == ""
}

func (a *app) blockToolLocked(message string) {
	a.command = ""
	a.toolSource = ""
	a.toolBlock = message
	a.setToolStatus(toolStatus{message: message})
}

func (a *app) toolBlockMessage() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.toolBlock != "" {
		return a.toolBlock
	}
	return a.installBlock
}

// statusMessageLocked lets a toolBlock outrank the install state: a refused
// nrfutil is never installed, so its message is the one that explains why.
func (a *app) statusMessageLocked() string {
	if a.toolBlock == "" && a.installBlock != "" {
		return a.installBlock
	}
	return a.toolMessage
}

func (a *app) currentCommand() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.command
}

func (a *app) currentSnapshot() snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.snapshotLocked()
}

func (a *app) snapshotLocked() snapshot {
	state := snapshot{
		Projects:     make([]projectState, len(a.projects)),
		Busy:         a.busy,
		ToolReady:    a.toolReady && a.installBlock == "",
		ToolMessage:  a.statusMessageLocked(),
		ToolPending:  a.toolBlock == "" && (a.installBlock == nrfutilCheckingText || a.installBlock == nrfutilInstallingText),
		ToolMissing:  a.toolMissing,
		ToolSource:   a.toolSource,
		ToolBlocked:  a.toolBlock != "" || a.installBlock != "",
		Command:      a.command,
		Version:      version,
		DevMode:      a.devMode,
		ToolWarnings: a.toolWarnings,
	}
	for i, p := range a.projects {
		erase := eraseRanges
		if p.eraseAll {
			erase = eraseAll
		}
		state.Projects[i] = projectState{ID: p.id, Name: p.name, LeftCount: p.leftCount, RightCount: p.rightCount, SideDetection: len(p.side) > 0, VersionDetection: len(p.version) > 0, Erase: erase}
		if a.serials != nil {
			if sp := a.serials.projects[p.id]; sp != nil {
				state.Projects[i].Serials = sp.view.Load()
			}
		}
		state.LeftCount += p.leftCount
		state.RightCount += p.rightCount
	}
	if len(a.projectWarnings) > 0 {
		state.ProjectWarnings = append([]string(nil), a.projectWarnings...)
	}
	if len(a.notices) > 0 {
		state.Notices = append([]string(nil), a.notices...)
	}
	if len(a.installTrace) > 0 {
		state.InstallTrace = append([]traceLine(nil), a.installTrace...)
	}
	return state
}

type nrfDevice struct {
	SerialNumber string `json:"serialNumber"`
	Traits       struct {
		JLink bool `json:"jlink"`
	} `json:"traits"`
}

type deviceSet struct {
	Devices []nrfDevice `json:"devices"`
}

type nrfMessage struct {
	Data struct {
		Devices []nrfDevice `json:"devices"`
		Data    *deviceSet  `json:"data"`
	} `json:"data"`
}

func parseJLinkSerials(output []byte) ([]string, error) {
	serials := make(map[string]struct{})
	validMessages := 0
	scanner := bufio.NewScanner(bytes.NewReader(output))
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var message nrfMessage
		if err := json.Unmarshal(line, &message); err != nil {
			continue
		}
		validMessages++
		collectJLinks(serials, message.Data.Devices)
		if message.Data.Data != nil {
			collectJLinks(serials, message.Data.Data.Devices)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("無法讀取 nrfutil JSON: %w", err)
	}
	if validMessages == 0 {
		return nil, errors.New("nrfutil 未回傳可解析的 JSON Lines")
	}

	result := make([]string, 0, len(serials))
	for serial := range serials {
		result = append(result, serial)
	}
	sort.Strings(result)
	return result, nil
}

func collectJLinks(serials map[string]struct{}, devices []nrfDevice) {
	for _, device := range devices {
		if device.Traits.JLink && device.SerialNumber != "" {
			serials[device.SerialNumber] = struct{}{}
		}
	}
}

func safeFilename(header *multipart.FileHeader) string {
	name := strings.ReplaceAll(header.Filename, "\\", "/")
	name = filepath.Base(name)
	if name == "." || name == "/" || name == "" {
		return "firmware.hex"
	}
	return name
}

type eventWriter struct {
	mu      sync.Mutex
	writer  http.ResponseWriter
	encoder *json.Encoder
	flusher http.Flusher
	pending string
	// The first done event wins; later output is drained but not written so
	// nrfutil's pipe never blocks, and finish keeps writes off a returned handler.
	finished bool
}

var errStreamFinished = errors.New("event stream already finished")

func newEventWriter(w http.ResponseWriter) *eventWriter {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	return &eventWriter{writer: w, encoder: json.NewEncoder(w), flusher: flusher}
}

func (w *eventWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	normalized := strings.ReplaceAll(string(p), "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	w.pending += normalized
	parts := strings.Split(w.pending, "\n")
	w.pending = parts[len(parts)-1]
	for _, line := range parts[:len(parts)-1] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if err := w.emitLocked(apiEvent{Level: "info", Message: line}); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (w *eventWriter) flushPending() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if strings.TrimSpace(w.pending) == "" {
		w.pending = ""
		return nil
	}
	message := w.pending
	w.pending = ""
	return w.emitLocked(apiEvent{Level: "info", Message: message})
}

func (w *eventWriter) event(level, message string, done, success bool, state *snapshot) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.emitLocked(apiEvent{Level: level, Message: message, Done: done, Success: success, State: state})
}

func (w *eventWriter) finish() {
	w.mu.Lock()
	w.finished = true
	w.mu.Unlock()
}

func (w *eventWriter) emitLocked(event apiEvent) error {
	if w.finished {
		if event.Done {
			return errStreamFinished
		}
		return nil
	}
	w.finished = event.Done
	if err := w.encoder.Encode(event); err != nil {
		return err
	}
	if w.flusher != nil {
		w.flusher.Flush()
	}
	return nil
}

// execCommand runs nrfutil detached from the terminal's signals and kills its
// whole process tree when ctx ends. nrfutil is a launcher that starts further
// processes (nrfutil -> nrfutil -> nrfutil-device); killing only the first one
// would leave the others writing to the target.
func execCommand(ctx context.Context, env nrfutilEnv, name string, args []string, output io.Writer) error {
	cmd, err := nrfutilCommand(ctx, name, os.Environ(), env, args...)
	if err != nil {
		return err
	}
	cmd.Stdout = output
	cmd.Stderr = output
	// A surviving descendant could keep the output pipe open; do not let that
	// block Wait forever after the kill.
	cmd.WaitDelay = killWaitDelay
	err = cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil {
		// nrfutil itself exited successfully; only a leftover descendant kept
		// the output pipe open. That is not a failed operation.
		return nil
	}
	return err
}

func nrfutilRunner(env nrfutilEnv) commandRunner {
	return func(ctx context.Context, name string, args []string, output io.Writer) error {
		return execCommand(ctx, env, name, args, output)
	}
}

// execNRFUtil reads the environment on every run: it is set only once the
// install flow is ready, and until then every nrfutil run is refused.
func (a *app) execNRFUtil(ctx context.Context, name string, args []string, output io.Writer) error {
	return execCommand(ctx, a.currentEnv(), name, args, output)
}

func (a *app) currentEnv() nrfutilEnv {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.env
}

var (
	probeTimeout   = 10 * time.Second
	probeWaitDelay = killWaitDelay
)

// probeNRFUtilCore runs only "nrfutil --version": the device command is a
// separate executable that a pinned hash does not cover. -set-nrfutil runs the
// install flow first, so env already points at the installed directory.
func probeNRFUtilCore(env nrfutilEnv, command string) toolStatus {
	path, err := exec.LookPath(command)
	if err != nil {
		return toolStatus{message: nrfutilNotFoundText}
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	coreVersion, err := versionOutputLine(ctx, env, coreVersionLine, path, "--version")
	if err != nil {
		return toolStatus{message: nrfutilCannotRunText, path: path}
	}
	return toolStatus{path: path, coreVersion: coreVersion}
}

func probeNRFUtil(env nrfutilEnv, command string) toolStatus {
	status := probeNRFUtilCore(env, command)
	if status.coreVersion == "" {
		return status
	}
	path, coreVersion := status.path, status.coreVersion

	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	deviceVersion, err := versionOutputLine(ctx, env, deviceVersionLine, path, "device", "--version")
	if err != nil {
		return toolStatus{message: nrfutilNoDeviceText, path: path, coreVersion: coreVersion}
	}
	return nrfutilReadyStatus(path, coreVersion, deviceVersion)
}

func nrfutilReadyStatus(path, coreVersion, deviceVersion string) toolStatus {
	return toolStatus{ready: true, message: coreVersion + " · " + deviceVersion, path: path, coreVersion: coreVersion, deviceVersion: deviceVersion}
}

// jLinkSearchGlobs lists glob patterns for the SEGGER J-Link executable in its
// standard install directories. It is a variable so tests can point it at a
// fixture. The SEGGER installer usually does NOT add J-Link to PATH, so we look
// here as well instead of forcing the operator to edit PATH.
var jLinkSearchGlobs = defaultJLinkGlobs()

func defaultJLinkGlobs() []string {
	switch runtime.GOOS {
	case "windows":
		var globs []string
		for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")} {
			if base == "" {
				continue
			}
			globs = append(globs,
				filepath.Join(base, "SEGGER", "JLink", "JLink.exe"),
				filepath.Join(base, "SEGGER", "JLink_*", "JLink.exe"),
			)
		}
		return globs
	case "darwin":
		return []string{
			"/Applications/SEGGER/JLink/JLinkExe",
			"/Applications/SEGGER/JLink_*/JLinkExe",
		}
	default:
		return []string{
			"/opt/SEGGER/JLink/JLinkExe",
			"/opt/SEGGER/JLink_*/JLinkExe",
		}
	}
}

// findJLinkInstall returns a SEGGER J-Link executable from the standard install
// locations. Preference order:
//  1. the current "JLink" install pointer (symlink / junction to the active pack)
//  2. the highest JLink_V* folder (e.g. V960 > V924a > V794), not filesystem order
func findJLinkInstall() (string, bool) {
	var best string
	var bestVer string
	for _, pattern := range jLinkSearchGlobs {
		matches, _ := filepath.Glob(pattern)
		for _, match := range matches {
			info, err := os.Stat(match)
			if err != nil || info.IsDir() {
				continue
			}
			dir := filepath.Base(filepath.Dir(match))
			// Current install name used by SEGGER on every OS ("JLink" → active pack).
			if strings.EqualFold(dir, "JLink") {
				return match, true
			}
			ver := versionFromJLinkDir(match)
			if best == "" || jLinkVersionGreater(ver, bestVer) {
				best, bestVer = match, ver
			}
		}
	}
	if best == "" {
		return "", false
	}
	return best, true
}

var (
	jLinkExpectedRe  = regexp.MustCompile(`"expectedVersion"\s*:\s*\{\s*"version"\s*:\s*"([^"]+)"`)
	jLinkInstalledRe = regexp.MustCompile(`"name"\s*:\s*"JlinkARM"\s*,\s*"version"\s*:\s*"([^"]+)"`)
	jLinkDetectedRe  = regexp.MustCompile(`Detected SEGGER J-Link version:\s*(\S+)`)
	jLinkCommanderRe = regexp.MustCompile(`J-Link Commander\s+(V[\d.]+[a-zA-Z]?)`)
	// SEGGER pack folders: JLink_V960, JLink_V924a, JLink_V794e — digits are
	// major+minor with a fixed 2-digit minor, optional single letter hotfix.
	jLinkDirVerRe = regexp.MustCompile(`(?i)JLink_V(\d{3,})([a-zA-Z]?)$`)
	jLinkSemVerRe = regexp.MustCompile(`(?i)^V?(\d+)\.(\d+)([a-zA-Z]?)$`)
)

// testedJLinkVersion asks nrfutil which J-Link version the device command was
// tested against, so a missing-J-Link message can name the right one. Returns
// "" when it cannot be determined.
func testedJLinkVersion(parent context.Context, env nrfutilEnv, command string) string {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	out, err := nrfutilCombinedOutput(ctx, env, command, "device", "--version", "--json")
	if err != nil {
		return ""
	}
	if m := jLinkExpectedRe.FindSubmatch(out); m != nil {
		return string(m[1])
	}
	return ""
}

func nrfutilCombinedOutput(ctx context.Context, env nrfutilEnv, command string, args ...string) ([]byte, error) {
	var output bytes.Buffer
	err := execCommand(ctx, env, command, args, &output)
	return output.Bytes(), err
}

// resolveJLink returns the absolute path of a J-Link CLI if installed (PATH or
// standard install dir). The SEGGER installer usually does not add PATH entries.
func resolveJLink() (path, source string, ok bool) {
	for _, name := range []string{"JLinkExe", "JLink"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, jLinkSourcePath, true
		}
	}
	path, ok = findJLinkInstall()
	return path, jLinkSourceInstall, ok
}

const (
	jLinkSourcePath    = "PATH"
	jLinkSourceInstall = "安裝目錄"
)

// normalizeJLinkVersion turns tags like JLink_V9.60 / V9.60 / 9.60 into "V9.60".
// Compact folder forms (JLink_V960 / JLink_V924a) are handled by versionFromJLinkDir,
// not here — stripping only the "JLink_" prefix would leave the misleading "V960".
func normalizeJLinkVersion(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	raw = strings.TrimPrefix(raw, "JLink_")
	raw = strings.TrimPrefix(raw, "jlink_")
	if raw == "" {
		return ""
	}
	// Compact pack id without dots (960, 924a) → expand like folder names.
	if m := jLinkDirVerRe.FindStringSubmatch("JLink_V" + strings.TrimPrefix(strings.TrimPrefix(raw, "V"), "v")); m != nil && !strings.Contains(raw, ".") {
		digits, suffix := m[1], m[2]
		if len(digits) >= 3 {
			return "V" + digits[:len(digits)-2] + "." + digits[len(digits)-2:] + suffix
		}
	}
	if raw[0] == 'V' || raw[0] == 'v' {
		return "V" + raw[1:]
	}
	return "V" + raw
}

// versionFromJLinkDir parses SEGGER install folder names.
//
//	JLink_V960  → V9.60
//	JLink_V924a → V9.24a
//	JLink_V794e → V7.94e
//
// Rule (SEGGER pack naming): after "JLink_V", all but the last two digits are the
// major version; the last two digits are the minor; an optional trailing letter is
// a hotfix suffix. Dotted names (JLink_V9.60) are not used for folder names on
// disk — those come from nrfutil / commander banners via normalizeJLinkVersion.
func versionFromJLinkDir(path string) string {
	dir := filepath.Base(filepath.Dir(path))
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		dir = filepath.Base(filepath.Dir(resolved))
	}
	m := jLinkDirVerRe.FindStringSubmatch(dir)
	if m == nil {
		return ""
	}
	digits, suffix := m[1], m[2]
	if len(digits) < 3 {
		return ""
	}
	major, minor := digits[:len(digits)-2], digits[len(digits)-2:]
	return "V" + major + "." + minor + suffix
}

// jLinkVersionGreater reports whether a is a higher SEGGER release than b.
// Empty versions sort lowest. Hotfix letter: V9.24 < V9.24a < V9.24b < V9.60.
func jLinkVersionGreater(a, b string) bool {
	am, ai, al, aok := parseJLinkVersion(a)
	bm, bi, bl, bok := parseJLinkVersion(b)
	if !aok {
		return false
	}
	if !bok {
		return true
	}
	if am != bm {
		return am > bm
	}
	if ai != bi {
		return ai > bi
	}
	// No letter is treated as the base release; letter hotfixes sort after it.
	return al > bl
}

func parseJLinkVersion(v string) (major, minor int, letter byte, ok bool) {
	v = normalizeJLinkVersion(v)
	m := jLinkSemVerRe.FindStringSubmatch(v)
	if m == nil {
		return 0, 0, 0, false
	}
	if _, err := fmt.Sscanf(m[1], "%d", &major); err != nil {
		return 0, 0, 0, false
	}
	if _, err := fmt.Sscanf(m[2], "%d", &minor); err != nil {
		return 0, 0, 0, false
	}
	if m[3] != "" {
		letter = m[3][0]
		if letter >= 'A' && letter <= 'Z' {
			letter += 'a' - 'A'
		}
	}
	return major, minor, letter, true
}

// versionFromJLinkExe runs the commander briefly and parses the banner version.
func versionFromJLinkExe(parent context.Context, exe string) string {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe)
	hideConsole(cmd)
	cmd.Stdin = strings.NewReader("exit\n")
	out, _ := cmd.CombinedOutput()
	if m := jLinkCommanderRe.FindSubmatch(out); m != nil {
		return normalizeJLinkVersion(string(m[1]))
	}
	return ""
}

// installedJLinkVersion prefers the version nrfutil actually loaded, then the
// install directory name, then the commander banner.
func installedJLinkVersion(parent context.Context, env nrfutilEnv, nrfutilCmd, jlinkExe string) string {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	if nrfutilCmd != "" {
		if out, err := nrfutilCombinedOutput(ctx, env, nrfutilCmd, "device", "--version", "--json"); err == nil {
			if m := jLinkInstalledRe.FindSubmatch(out); m != nil {
				return normalizeJLinkVersion(string(m[1]))
			}
		}
		if out, err := nrfutilCombinedOutput(ctx, env, nrfutilCmd, "device", "--version"); err == nil {
			if m := jLinkDetectedRe.FindSubmatch(out); m != nil {
				return normalizeJLinkVersion(string(m[1]))
			}
		}
	}
	if v := versionFromJLinkDir(jlinkExe); v != "" {
		return v
	}
	return versionFromJLinkExe(parent, jlinkExe)
}

// jLinkStatusLabel is the preflight fragment when the version is known,
// e.g. "SEGGER J-Link V9.60 OK". version must be non-empty.
func jLinkStatusLabel(version string) string {
	return "SEGGER J-Link " + version + " OK"
}

// suggestedJLinkVersion is the pack version nrfutil-device was tested with
// (e.g. "V9.24a"), or "" if unknown. Prefer this over any host-local install.
func suggestedJLinkVersion(ctx context.Context, env nrfutilEnv, command string) string {
	return normalizeJLinkVersion(testedJLinkVersion(ctx, env, command))
}

func suggestedJLinkVersionWith(env nrfutilEnv) func(string) string {
	return func(command string) string { return suggestedJLinkVersion(context.Background(), env, command) }
}

// jLinkInstallHint appends the nrfutil-tested version when available so the
// operator knows which pack to download.
func jLinkInstallHint(ctx context.Context, env nrfutilEnv, command string) string {
	if v := suggestedJLinkVersion(ctx, env, command); v != "" {
		return "建議版本 " + v + "（nrfutil device tested 版，較新版通常亦可）"
	}
	return "請至 SEGGER 官網下載 J-Link Software and Documentation Pack"
}

// jLinkMissingMessage asks the operator to install into the standard path.
func jLinkMissingMessage(ctx context.Context, env nrfutilEnv, command string) string {
	return "找不到 SEGGER J-Link；請安裝 J-Link Software（SEGGER 官網），" +
		jLinkInstallHint(ctx, env, command) +
		"。裝到標準路徑即可、不必手動設 PATH"
}

// jLinkUnknownVersionMessage is used when a binary is present but no install
// version can be read — treat as broken install and ask for a clean reinstall.
func jLinkUnknownVersionMessage(ctx context.Context, env nrfutilEnv, command string) string {
	return "偵測到 SEGGER J-Link 但讀不到安裝版本，請重新安裝 J-Link Software（SEGGER 官網），" +
		jLinkInstallHint(ctx, env, command) +
		"。裝到標準路徑後重開程式"
}

// probeJLink reports whether a usable SEGGER J-Link install is present (PATH or
// standard install dir) and its version can be read. On success the second
// return is the version (e.g. "V9.60"). On failure it is a human error asking
// to install or reinstall. The actual probe link is verified later by
// `nrfutil device list`. exe names the executable found when its version
// cannot be read, so the run log can tell a missing install from an
// unrecognised one.
func probeJLink(ctx context.Context, env nrfutilEnv, command string) (ok bool, detail, exe string) {
	path, source, found := resolveJLink()
	if !found {
		return false, jLinkMissingMessage(ctx, env, command), ""
	}
	ver := installedJLinkVersion(ctx, env, command, path)
	if ver == "" {
		return false, jLinkUnknownVersionMessage(ctx, env, command), "J-Link 執行檔：" + path + "（來源：" + source + "）"
	}
	return true, ver, ""
}

// preflight aggregates the environment checks and names whichever tool is missing.
func preflight(env nrfutilEnv, command string) toolStatus {
	return withJLinkCheck(context.Background(), env, command, probeNRFUtil(env, command))
}

func preflightWith(env nrfutilEnv) func(string) toolStatus {
	return func(command string) toolStatus { return preflight(env, command) }
}

// preflightInstalled reuses the two version lines the install flow has just
// confirmed, so the tool check does not run the same queries again. ctx is the
// install's own, so a stop request also ends the J-Link queries that follow.
func preflightInstalled(ctx context.Context, command string, result nrfutilInstallResult) toolStatus {
	path, err := exec.LookPath(command)
	if err != nil {
		path = command
	}
	return withJLinkCheck(ctx, result.env, command, nrfutilReadyStatus(path, result.coreVersion, result.deviceVersion))
}

func withJLinkCheck(ctx context.Context, env nrfutilEnv, command string, status toolStatus) toolStatus {
	if !status.ready {
		return status
	}
	ok, jmsg, exe := probeJLink(ctx, env, command)
	status.jLinkReady = ok
	status.jLinkDetail = jmsg
	status.jLinkExe = exe
	if !ok {
		status.ready = false
		status.message = jmsg
		return status
	}
	status.message += " · " + jLinkStatusLabel(jmsg)
	return status
}

var (
	coreVersionLine   = regexp.MustCompile(`^nrfutil\s+\d+\.\d+\.\d+`)
	deviceVersionLine = regexp.MustCompile(`^nrfutil-device\s+\d+\.\d+\.\d+`)
)

// findVersionLine searches every line because the launcher can print other
// notices before the version line, on its first run or when a newer version
// is available.
func findVersionLine(output string, pattern *regexp.Regexp) (string, bool) {
	for _, line := range strings.FieldsFunc(output, func(r rune) bool { return r == '\n' || r == '\r' }) {
		line = strings.TrimSpace(line)
		if pattern.MatchString(line) {
			return line, true
		}
	}
	return "", false
}

// versionOutputLine shares execCommand's isolation and tree kill: a candidate
// that leaves a descendant holding its output would otherwise block
// CombinedOutput long after the timeout.
func versionOutputLine(ctx context.Context, env nrfutilEnv, pattern *regexp.Regexp, name string, args ...string) (string, error) {
	run := runNRFUtil(ctx, 0, name, os.Environ(), env, args...)
	if run.err != nil {
		return "", run.err
	}
	line, ok := findVersionLine(run.output, pattern)
	if !ok {
		return "", errors.New("no version line in output")
	}
	return line, nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

var browserOpener = openBrowser

// nrfutilBinaryName is the bundled nrfutil filename for this OS.
func nrfutilBinaryName() string {
	if runtime.GOOS == "windows" {
		return "nrfutil.exe"
	}
	return "nrfutil"
}

var executablePath = os.Executable

// bundledNRFUtilDirs lists the 3rd/ folders shipped with the release: next to
// the executable and one level up. The working directory is never searched,
// because launching from a shared or download folder would otherwise run (and
// un-quarantine) whatever 3rd/nrfutil someone left there. os.Executable does
// not resolve symlinks on macOS, so a link in such a folder is resolved first.
func bundledNRFUtilDirs() []string {
	exe, err := executablePath()
	if err != nil {
		return nil
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return nil
	}
	exeDir := filepath.Dir(exe)
	return []string{filepath.Join(exeDir, "3rd"), filepath.Join(exeDir, "..", "3rd")}
}

// findBundledNRFUtil returns the first bundled nrfutil executable found in dirs.
func findBundledNRFUtil(dirs []string) (string, bool) {
	name := nrfutilBinaryName()
	for _, dir := range dirs {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, true
		}
	}
	return "", false
}

// An empty command means no nrfutil may run, not "look it up on PATH".
type nrfutilChoice struct {
	command        string
	source         string
	block          string
	rejectedPath   string
	rejectedSource string
	warnings       []string
}

func resolveNRFUtil(dev bool, configPath string) nrfutilChoice {
	var choice nrfutilChoice
	if path := strings.TrimSpace(os.Getenv("NRFUTIL_PATH")); path != "" {
		if dev {
			return nrfutilChoice{command: path, source: toolSourceEnv}
		}
		choice.warnings = append(choice.warnings, ignoredNRFUtilPath)
	}
	pinMissing := false
	if configPath != "" {
		config, err := loadStationConfig(configPath)
		if err != nil {
			choice.block = nrfutilConfigInvalidText
			return choice
		}
		if pin := config.NRFUtil; pin != nil {
			err := verifyPinnedNRFUtil(*pin)
			switch {
			case err == nil:
				choice.command, choice.source = pin.Path, toolSourcePinned
				return choice
			case errors.Is(err, fs.ErrNotExist):
				pinMissing = true
			default:
				choice.block, choice.rejectedPath, choice.rejectedSource = nrfutilReplacedText, pin.Path, toolSourcePinned
				return choice
			}
		}
	}
	if path, ok, trusted := useBundledNRFUtil(bundledNRFUtilDirs()); ok {
		if !trusted {
			if pinMissing {
				choice.warnings = append(choice.warnings, pinnedMissingBlockText)
			}
			choice.block, choice.rejectedPath, choice.rejectedSource = nrfutilReplacedText, path, toolSourceBundled
			return choice
		}
		if pinMissing {
			choice.warnings = append(choice.warnings, pinnedMissingText)
		}
		choice.command, choice.source = path, toolSourceBundled
		return choice
	}
	if dev {
		if pinMissing {
			choice.warnings = append(choice.warnings, pinnedMissingPathText)
		}
		choice.command, choice.source = "nrfutil", toolSourcePath
		return choice
	}
	if pinMissing {
		choice.warnings = append(choice.warnings, pinnedMissingBlockText)
	}
	if _, err := exec.LookPath("nrfutil"); err == nil {
		choice.warnings = append(choice.warnings, pathNotAdoptedText)
	}
	choice.block = nrfutilUnavailableText
	return choice
}

// resolveStationNRFUtil treats an unknown config directory as "no pin" so the
// station can still use the bundled copy, but says so on the console and page.
func resolveStationNRFUtil(dev bool) nrfutilChoice {
	configPath, err := stationConfigPath()
	if err != nil {
		choice := resolveNRFUtil(dev, "")
		choice.warnings = append([]string{configDirUnavailableText + err.Error()}, choice.warnings...)
		return choice
	}
	return resolveNRFUtil(dev, configPath)
}

func (c nrfutilChoice) rejectedText() string {
	if c.block == "" || c.rejectedPath == "" {
		return ""
	}
	return "nrfutil 來源：" + sourceLabel(c.rejectedSource) + "，未採用：" + logSafe(c.rejectedPath)
}

func choiceProbe(choice nrfutilChoice, probe func(string) toolStatus) func(string) toolStatus {
	if choice.block != "" {
		return func(string) toolStatus { return toolStatus{message: choice.block} }
	}
	return probe
}

func startupApp(choice nrfutilChoice, probe func(string) toolStatus, out io.Writer) *app {
	for _, line := range choice.warnings {
		fmt.Fprintln(out, line)
	}
	status := choiceProbe(choice, probe)(choice.command)
	application := newApp(choice.command, nil, status.ready, status.message)
	if choice.block != "" {
		fmt.Fprintln(out, choice.block)
		application.blockToolLocked(choice.block)
		application.toolRejected = choice.rejectedText()
	} else {
		application.setToolStatus(status)
		application.toolSource = choice.source
	}
	application.toolWarnings = choice.warnings
	return application
}

// useBundledNRFUtil is the single place that accepts the bundled copy. A copy
// that is found but not trusted is left untouched, so a replaced file is not
// made executable or un-quarantined.
func useBundledNRFUtil(dirs []string) (path string, found, trusted bool) {
	path, found = findBundledNRFUtil(dirs)
	if !found {
		return "", false, false
	}
	if bundledNRFUtilSHA256 != "" {
		if sum, err := hashFile(path); err != nil || sum != bundledNRFUtilSHA256 {
			return path, true, false
		}
	}
	prepareBundled(path)
	return path, true, true
}

func sourceLabel(source string) string {
	switch source {
	case toolSourcePinned:
		return "釘選（設定檔）"
	case toolSourceBundled:
		return "內附（3rd/）"
	case toolSourceEnv:
		return "NRFUTIL_PATH"
	case toolSourceUpload:
		return "上傳"
	case toolSourcePath:
		return "PATH"
	}
	return source
}

// prepareBundled makes a bundled tool runnable. Zipping can drop the exec bit,
// and a downloaded macOS copy carries com.apple.quarantine which Gatekeeper
// blocks; clearing it here spares the operator a manual "allow" step. Both are
// best-effort.
func prepareBundled(path string) {
	_ = os.Chmod(path, 0o755)
	if runtime.GOOS == "darwin" {
		_ = exec.Command("xattr", "-d", "com.apple.quarantine", path).Run()
	}
}

func main() {
	// ContinueOnError lets the GUI build show a parse error; flagErrorExit keeps
	// the ExitOnError exit codes.
	flag.CommandLine.Init(os.Args[0], flag.ContinueOnError)
	noBrowser := flag.Bool("no-browser", false, "serve only; do not launch a browser")
	showVersion := flag.Bool("version", false, "print version and exit")
	// :0 = OS picks a free port. Set e.g. 127.0.0.1:17832 for a fixed factory port.
	addr := flag.String("addr", "127.0.0.1:0", "loopback listen address (host:port)")
	check := flag.Bool("check", false, "check the tool environment and the J-Link, print the result, and exit")
	projectsFlag := flag.String("projects", "", "directory holding one folder per project, each with a project.json")
	dev := flag.Bool("dev", false, "developer mode (not for production): allows NRFUTIL_PATH, nrfutil on PATH, and uploading nrfutil from the page")
	setNRFUtil := flag.String("set-nrfutil", "", "pin the nrfutil executable at this path (with its SHA-256) in the station config, and exit")
	unsetNRFUtil := flag.Bool("unset-nrfutil", false, "remove the pinned nrfutil from the station config, and exit")
	if err := flag.CommandLine.Parse(os.Args[1:]); err != nil {
		os.Exit(flagErrorExit(err))
	}

	logs := startRunLog(os.Stdout, os.Stderr, time.Now(), os.Getpid())
	stdout, stderr := logs.stdout, logs.stderr
	if guiBuild() {
		redirectCrashOutput(logs)
	}

	given := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { given[f.Name] = true })
	given["unset-nrfutil"] = *unsetNRFUtil
	if err := earlyExitConflict(given); err != nil {
		fmt.Fprintln(stderr, err)
		commandLineDialog(err.Error())
		os.Exit(2)
	}

	if *showVersion {
		fmt.Fprintf(stdout, "nRF Factory %s (%s, built %s)\n", version, commit, date)
		return
	}

	homeWarning := ""
	if !*dev && !*unsetNRFUtil {
		homeWarning = claimNRFUtilHome()
	}

	if given["set-nrfutil"] || *unsetNRFUtil {
		if homeWarning != "" {
			fmt.Fprintln(stdout, homeWarning)
		}
		var pinErrors bytes.Buffer
		code := runPinCommand(given["set-nrfutil"], *dev, *setNRFUtil, stdout, teeWriter{stderr, &pinErrors})
		if code != 0 {
			commandLineDialog(strings.TrimSpace(pinErrors.String()))
		}
		os.Exit(code)
	}

	if *check {
		if !runStationCheck(*dev, homeWarning, stdout) {
			os.Exit(1)
		}
		return
	}

	if *dev {
		fmt.Fprintln(stdout, devModeNotice)
	}

	listenAddr := strings.TrimSpace(*addr)
	if listenAddr == "" {
		listenAddr = "127.0.0.1:0"
	}
	if err := validateListenAddr(listenAddr); err != nil {
		fatal(stderr, 2, err.Error())
		return
	}
	token, err := newSessionToken()
	if err != nil {
		fatal(stderr, 1, fmt.Sprint("無法產生連線金鑰：", err))
		return
	}

	if n := removeStaleFirmware(os.TempDir(), staleFirmwareAge, time.Now()); n > 0 {
		fmt.Fprintf(stdout, "已清除 %d 個先前殘留的暫存韌體檔\n", n)
	}
	if n := removeLegacyToolCopies(os.TempDir()); n > 0 {
		fmt.Fprintf(stdout, "已清除 %d 個舊版殘留的 nrfutil 副本\n", n)
	}

	if !*noBrowser {
		if dir, err := appProfileDir(); err == nil && profileInUse(dir) {
			fatal(stderr, 1, profileInUseMessage)
			return
		}
	}

	listener, err := net.Listen("tcp", listenAddr)
	if err != nil {
		if msg, ok := listenErrorMessage(listenAddr, err); ok {
			fatal(stderr, 1, msg)
			return
		}
		fatal(stderr, 1, err.Error())
		return
	}
	if err := checkBoundAddr(listener.Addr()); err != nil {
		listener.Close()
		fatal(stderr, 2, err.Error())
		return
	}
	authority := listener.Addr().String()

	choice := resolveStationNRFUtil(*dev)
	if homeWarning != "" {
		choice.warnings = append(choice.warnings, homeWarning)
	}
	var application *app
	installPending := !*dev && choice.block == ""
	if installPending {
		application = startupInstallApp(choice, stdout)
	} else {
		env := nrfutilEnv{}
		if *dev {
			env = passthroughNRFUtilEnv()
		}
		application = startupApp(choice, preflightWith(env), stdout)
		application.env = env
	}
	application.devMode = *dev
	application.attachRunLog(logs)
	if !installPending {
		fmt.Fprintln(application.runLog, application.toolCheckLog("工具檢查："))
	}
	projects, projectWarnings := loadProjects(resolveProjectsDir(*projectsFlag))
	if warning := projectsFlagWarning(*projectsFlag, len(projects)); warning != "" {
		projectWarnings = append([]string{warning}, projectWarnings...)
	}
	application.setProjects(projects, projectWarnings)
	for _, p := range projects {
		fmt.Fprintf(stdout, "專案：%s（%s）\n", p.name, p.id)
	}
	for _, warning := range projectWarnings {
		fmt.Fprintln(stdout, warning)
	}
	state, stateErr := stateDir()
	if stateErr == nil {
		application.inflightDir = filepath.Join(state, inflightDirName)
		application.notices = scanInflight(application.inflightDir)
		for _, notice := range application.notices {
			fmt.Fprintln(stdout, notice)
		}
	} else {
		fmt.Fprintf(stderr, "無法取得狀態目錄，本次執行不寫未確認燒錄標記：%v\n", stateErr)
	}
	application.attachSerials(state, stateErr, stdout)

	url := "http://" + authority + "/#token=" + token
	fmt.Fprintf(stdout, "nRF Factory %s\n", version)
	fmt.Fprintln(stdout, "nRF Factory:", url)

	server := &http.Server{
		Handler:           serverHandler(application, authority, token),
		ReadHeaderTimeout: 5 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, shutdownSignals()...)
	survivePipeClosedOutput()
	if installPending {
		application.startNRFUtilInstall(stationInstallOptions(choice.command, stationFlashActive(), installTraceWriter{application, application.console}))
	}

	launch := func() (*browserSession, string) { return launchWindow(url, *noBrowser, guiBuild(), stdout) }
	stop := func(session *browserSession) int {
		// A nil channel blocks forever, so without an app window only a signal or a
		// server failure ends the wait.
		var browserClosed <-chan struct{}
		if session != nil {
			browserClosed = session.done
		}
		limits := stopLimits{wait: shutdownWaitLimit, grace: closeGrace, termDeadline: termDeadline}
		return runStop(application, guiBuild(), session, server, sigCh, browserClosed, serveErr, limits, stdout)
	}
	fail := func(code int, message string, notices ...string) { fatal(stderr, code, message, notices...) }
	if code := serveWindow(application, guiBuild(), launch, stop, fail); code != 0 {
		os.Exit(code)
	}
}

// launchWindow opens a dedicated Chrome/Edge app window whose close ends the
// session. Without one the console build hands the URL to the default browser
// and cannot tell whether a tab opened. The GUI build does not fall back,
// since without the app window nothing could stop it, so it returns the
// problem to report instead.
func launchWindow(url string, noBrowser, gui bool, out io.Writer) (*browserSession, string) {
	if noBrowser {
		if gui {
			fmt.Fprintln(out, guiNoBrowserWarning)
			fmt.Fprintln(out, "未開啟瀏覽器；用上面完整的網址（含 # 之後）自行開啟")
			return nil, ""
		}
		fmt.Fprintln(out, "未開啟瀏覽器；用上面完整的網址（含 # 之後）自行開啟，按 Ctrl+C 停止")
		return nil, ""
	}
	s, err := startAppWindow(url)
	if err == nil {
		if gui {
			fmt.Fprintln(out, guiStopHint)
		} else {
			fmt.Fprintln(out, "關閉 app 視窗或按 Ctrl+C 即停止 nRF Factory")
		}
		return s, ""
	}
	if gui {
		if errors.Is(err, errNoBrowser) {
			return nil, guiNoBrowserMessage
		}
		return nil, guiWindowFailedPrefix + logSafe(err.Error())
	}
	lead := "找不到 Chrome 或 Edge"
	if !errors.Is(err, errNoBrowser) {
		lead = "無法開啟 app 視窗（" + logSafe(err.Error()) + "）"
	}
	if err := browserOpener(url); err != nil {
		log.Printf("open browser: %v", err)
		fmt.Fprintln(out, lead+"，也無法交給系統的預設瀏覽器開啟；用上面完整的網址（含 # 之後）自行開啟，按 Ctrl+C 停止")
		return nil, ""
	}
	fmt.Fprintln(out, lead+"，已把網址交給系統的預設瀏覽器；沒有看到分頁時，先回應系統跳出的視窗，或用上面完整的網址（含 # 之後）自行開啟；按 Ctrl+C 停止")
	return nil, ""
}

// An app window that ends before it ever requested the page usually handed
// its URL to an older window still holding the browser profile; that can slip
// past profileInUse when two starts race through preflight.
func closedBeforePageLoad(gui bool, session *browserSession, a *app) bool {
	return gui && session.closedByUser() && !a.pageServed.Load()
}

type stopSession interface {
	kill()
}

type stopServer interface {
	Shutdown(ctx context.Context) error
}

// termDeadline is injected so the Windows console-close path is tested everywhere.
type stopLimits struct {
	wait         time.Duration
	grace        time.Duration
	termDeadline func(os.Signal) bool
}

func runStop(a *app, gui bool, session stopSession, server stopServer, sig <-chan os.Signal, browserClosed <-chan struct{}, serveErr <-chan error, limits stopLimits, out io.Writer) int {
	deadline := false
	select {
	case <-browserClosed:
		fmt.Fprintln(out, "app 視窗已關閉，停止服務")
	case s := <-sig:
		// Halt before printing: on a Windows VM the write nrfutil started only
		// 112 to 126 ms after the close arrived (2026-12-02).
		deadline = limits.termDeadline(s)
		if deadline {
			a.haltNewWrites()
		}
		fmt.Fprintf(out, "收到 %s，停止服務\n", s)
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Print(err)
		}
	}
	a.held.keep()

	a.stopAccepting()
	installLimit := abortGrace
	if deadline {
		installLimit = limits.grace
	}
	a.abortNRFUtilInstall(installLimit)
	forced := false
	if a.isBusy() && !deadline {
		if gui {
			fmt.Fprintln(out, "作業仍在進行，等待完成後才停止")
		} else {
			fmt.Fprintln(out, "作業仍在進行，等待完成後才停止（再按一次 Ctrl+C 可強制停止）")
		}
		reason, deadlineSignal := waitUntilIdle(a, sig, limits.wait, out, limits.termDeadline)
		deadline = deadlineSignal
		if reason != "" {
			forced = true
			fmt.Fprintln(out, reason+"，強制停止：中止 nrfutil；若正在燒錄，目標可能只寫入一部分，請重新燒錄")
			a.abortOperations()
			// Wait for the aborted handler to reap nrfutil and release busy (a
			// nil signal channel means only the grace period ends the wait).
			// server.Shutdown below then lets that handler send its final
			// event and run its cleanup, which deletes the temporary firmware.
			if reason, _ := waitUntilIdle(a, nil, abortGrace, io.Discard, nil); reason != "" {
				log.Print("nrfutil 未在期限內結束")
			}
		}
	}
	// nrfutil keeps writing after we exit, so it keeps its files and tool, the
	// marker stays for the next start, and the app window keeps the last event.
	if deadline {
		a.haltNewWrites()
		if !finishWithinGrace(a, limits.grace, out) {
			return 1
		}
	}

	shutdownLimit := 5 * time.Second
	if deadline {
		shutdownLimit = closeShutdownLimit
	}
	session.kill()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownLimit)
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
	cancel()
	a.removeToolDir()
	if forced {
		// A forced stop is not a clean exit; scripts must be able to tell.
		return 1
	}
	return 0
}

// The unconfirmed event goes out only once the grace is spent, so a flash that
// finishes in time keeps its real result.
func finishWithinGrace(a *app, grace time.Duration, out io.Writer) bool {
	if reason, _ := waitUntilIdle(a, nil, grace, io.Discard, nil); reason == "" || !a.isBusy() {
		return true
	}
	stream := a.activeStream()
	if stream == nil {
		fmt.Fprintln(out, closeOperationNotice)
		return false
	}
	// Known window, only narrowed by the re-check above: finishProjectFlash clears
	// busy before it logs, releases the marker and sends the result, so a flash
	// ending just after the re-check shows unconfirmed yet leaves no reminder.
	message := closeUnconfirmedEvent
	if a.retryWaiting.Load() {
		message = closeRetryWaitEvent
	}
	if errors.Is(stream.event("error", message, true, false, nil), errStreamFinished) {
		return true
	}
	fmt.Fprintln(out, message)
	fmt.Fprintln(out, closeExitNotice)
	return false
}

// waitUntilIdle blocks until no operation is running and returns "". It gives
// up early and returns the reason when os.Interrupt arrives on sig or limit
// passes, and returns true when a signal for which hasDeadline reports a
// system deadline arrives. Other signals only print stopRequestNotice to out,
// once: closing the console window, logoff and shutdown arrive as SIGTERM and
// must not leave a partly written target; only an explicit Ctrl+C may force
// the stop. A nil hasDeadline treats no signal as having a deadline.
func waitUntilIdle(a *app, sig <-chan os.Signal, limit time.Duration, out io.Writer, hasDeadline func(os.Signal) bool) (string, bool) {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(limit)
	defer timeout.Stop()
	noticed := false
	for a.isBusy() {
		select {
		case s := <-sig:
			if s == os.Interrupt {
				return fmt.Sprintf("收到 %s", s), false
			}
			if hasDeadline != nil && hasDeadline(s) {
				a.haltNewWrites()
				return "", true
			}
			if !noticed {
				noticed = true
				fmt.Fprintln(out, stopRequestNotice)
			}
		case <-ticker.C:
		case <-timeout.C:
			return "等待逾時", false
		}
	}
	return "", false
}
