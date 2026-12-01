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

func runCheck(command string, probe func(string) toolStatus, testedJLink func(string) string, run commandRunner, out io.Writer) bool {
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
