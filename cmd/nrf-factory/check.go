package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"time"
)

const checkListTimeout = 30 * time.Second

var checkConnectTimeout = 10 * time.Second

const (
	checkConnectOK       = "[PASS] J-Link 可連線，目標有回應"
	checkConnectFailed   = "[FAIL] J-Link 列得到但無法連線：剛強制停止過燒錄的話，請等約 10 秒再檢查一次；仍然如此再重新插拔 J-Link 的 USB，並確認沒有其他程式正在使用它"
	checkConnectTimedOut = "[FAIL] J-Link 連線逾時：請確認沒有其他程式或另一個 nRF Factory 正在使用這顆 J-Link，再重新插拔它的 USB 後檢查一次"
	checkConnectNoTarget = "[INFO] J-Link 可連線，但目標沒有回應（沒接板子、板子沒上電，或 J-Link 正被其他程式使用時會這樣）"
	checkConnectError    = "[FAIL] J-Link 連線檢查失敗："
	checkConnectSkipped  = "[INFO] 另一個 nRF Factory 正在燒錄或剛被結束，略過 J-Link 連線檢查；請等燒錄結束後再檢查一次"
	checkSerialNotFound  = "no devices with requested serial number"

	checkConnectDetailMaxRunes = 200
)

// Phrases nrfutil device device-info printed when the target was not powered (measured 2026-12-02).
var checkTargetSilentPhrases = []string{"coresight", "low_voltage"}

// Phrases nrfutil device device-info printed when the J-Link opened but could not identify the target, run from another state directory while a killed nrfutil-device's child still held the probe or another instance was flashing; all recovered within about 10 s (measured on a Windows 11 VM, #145).
// Kept out of probeOpenFailures: a DebugPort register failure also appears mid-write, where the flash flow must not retry.
// Checked before checkTargetSilentPhrases: the one measured unpowered output (2026-12-02) had none of these; a mix is unmeasured and treated as probe-side.
var checkTargetUnidentifiedPhrases = []string{"unknown part number", "unknown device family", "failed to read debugport register"}

func runCheck(command string, probe func(string) toolStatus, testedJLink func(string) string, run commandRunner, inflightDir string, out io.Writer) bool {
	passed := true
	report := func(ok bool, item, detail string) {
		level := "PASS"
		if !ok {
			level = "FAIL"
			passed = false
		}
		_, _ = fmt.Fprintf(out, "[%s] %s：%s\n", level, item, detail)
	}
	const notReady = "無法檢查（nrfutil 未就緒）"

	status := probe(command)
	coreOK := status.coreVersion != ""
	deviceOK := coreOK && status.deviceVersion != ""

	if coreOK {
		report(true, "nrfutil", status.path+" · "+status.coreVersion)
	} else {
		report(false, "nrfutil", status.message)
	}

	switch {
	case deviceOK:
		report(true, "nrfutil device", status.deviceVersion)
	case coreOK:
		report(false, "nrfutil device", status.message)
	default:
		report(false, "nrfutil device", notReady)
	}

	if deviceOK {
		report(status.jLinkReady, "J-Link 軟體", status.jLinkDetail)
		if status.jLinkExe != "" {
			_, _ = fmt.Fprintf(out, "[INFO] %s\n", logSafe(status.jLinkExe))
		}
		if v := testedJLink(command); v != "" {
			_, _ = fmt.Fprintf(out, "[INFO] J-Link 建議版本：%s\n", v)
		}
	} else {
		report(false, "J-Link 軟體", notReady)
	}

	if deviceOK {
		serials, err := checkListJLinks(command, run)
		switch {
		case err != nil:
			report(false, "J-Link", err.Error())
		case len(serials) == 0:
			report(false, "J-Link", "找不到 J-Link")
		case len(serials) > 1:
			report(false, "J-Link", "找到多個 J-Link，請只保留一個："+strings.Join(serials, ", "))
		default:
			report(true, "J-Link", serials[0])
			// Two nrfutil processes on one J-Link made the running flash fail (measured 2026-12-02, 3 of 3).
			if passed && inflightActive(inflightDir, time.Now()) {
				_, _ = fmt.Fprintln(out, checkConnectSkipped)
			} else if passed {
				ok, line := checkConnectJLink(command, serials[0], run)
				_, _ = fmt.Fprintln(out, line)
				passed = ok
			}
		}
	} else {
		report(false, "J-Link", notReady)
	}

	if passed {
		_, _ = io.WriteString(out, "檢查通過\n")
	} else {
		_, _ = io.WriteString(out, "檢查未通過\n")
	}
	return passed
}

func checkListJLinks(command string, run commandRunner) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), checkListTimeout)
	defer cancel()
	var discovery bytes.Buffer
	if err := run(ctx, command, []string{"device", "list", "--traits", "jlink", "--json"}, &discovery); err != nil {
		detail := strings.Join(strings.Fields(discovery.String()), " ")
		if detail == "" {
			return nil, fmt.Errorf("無法列舉 J-Link: %w", err)
		}
		return nil, fmt.Errorf("無法列舉 J-Link: %s", detail)
	}
	serials, err := parseJLinkSerials(discovery.Bytes())
	if err != nil {
		return nil, fmt.Errorf("無法列舉 J-Link: %w", err)
	}
	return serials, nil
}

func checkConnectJLink(command, serial string, run commandRunner) (bool, string) {
	ctx, cancel := context.WithTimeout(context.Background(), checkConnectTimeout)
	defer cancel()
	var output bytes.Buffer
	// device-info reads the target's identity over SWD without resetting or halting it (measured 2026-12-02, nrfutil-device 2.19.1 and 2.19.4).
	err := run(ctx, command, []string{"device", "device-info", "--serial-number", serial}, &output)
	return checkConnectResult(err, ctx.Err() != nil, output.Bytes())
}

func checkConnectResult(err error, timedOut bool, output []byte) (bool, string) {
	text := strings.ToLower(string(output))
	switch {
	case err == nil:
		return true, checkConnectOK
	case timedOut:
		return false, checkConnectTimedOut
	case probeOpenFailed(output) || strings.Contains(text, checkSerialNotFound):
		return false, checkConnectFailed
	}
	for _, phrase := range checkTargetUnidentifiedPhrases {
		if strings.Contains(text, phrase) {
			return false, checkConnectFailed
		}
	}
	for _, phrase := range checkTargetSilentPhrases {
		if strings.Contains(text, phrase) {
			return true, checkConnectNoTarget
		}
	}
	detail := checkConnectDetail(string(output))
	if detail == "" {
		detail = checkConnectDetail(err.Error())
	}
	return false, checkConnectError + detail
}

func checkConnectDetail(s string) string {
	s = strings.Map(func(r rune) rune {
		if isHiddenNameRune(r) {
			return ' '
		}
		return r
	}, s)
	runes := []rune(strings.Join(strings.Fields(s), " "))
	if len(runes) > checkConnectDetailMaxRunes {
		return string(runes[:checkConnectDetailMaxRunes]) + "…"
	}
	return string(runes)
}
