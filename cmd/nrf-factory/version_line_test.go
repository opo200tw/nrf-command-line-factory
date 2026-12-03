package main

import (
	"regexp"
	"testing"
)

func TestFindVersionLine(t *testing.T) {
	const (
		core   = "nrfutil 8.2.0 (c910332 2026-04-21)"
		device = "nrfutil-device 2.19.4 (ae7891d 2026-06-30)"
		notice = "A new version of nrfutil is available: nrfutil 9.0.0. Run nrfutil self-upgrade to update."
	)
	cases := []struct {
		name    string
		pattern *regexp.Regexp
		output  string
		want    string
		wantOK  bool
	}{
		{"core on the first line", coreVersionLine, core + "\n", core, true},
		{"core fake suffix", coreVersionLine, "nrfutil 9.9.9-fake\n", "nrfutil 9.9.9-fake", true},
		{"core after a notice", coreVersionLine, notice + "\n" + core + "\n", core, true},
		{"core after blank lines and notices", coreVersionLine, "\n\nInstalling nrfutil core...\n" + notice + "\n\n" + core + "\n", core, true},
		{"core with CRLF", coreVersionLine, notice + "\r\n\r\n" + core + "\r\n", core, true},
		{"core after a carriage-return progress line", coreVersionLine, "Downloading 50%\rDownloading 100%\r" + core + "\n", core, true},
		{"core indented is trimmed", coreVersionLine, "  " + core + "  \n", core, true},
		{"core only a notice", coreVersionLine, notice + "\n", "", false},
		{"core empty", coreVersionLine, "", "", false},
		{"core skips the device line", coreVersionLine, device + "\n" + core + "\n", core, true},
		{"core does not take a device line", coreVersionLine, device + "\n", "", false},
		{"core needs three numbers", coreVersionLine, "nrfutil 8.2\n", "", false},
		{"core not at line start", coreVersionLine, "Version: " + core + "\n", "", false},
		{"device on the first line", deviceVersionLine, device + "\n", device, true},
		{"device after a notice", deviceVersionLine, notice + "\n\n" + device + "\n", device, true},
		{"device with CRLF", deviceVersionLine, notice + "\r\n" + device + "\r\n", device, true},
		{"device skips the core line", deviceVersionLine, core + "\n" + device + "\n", device, true},
		{"device does not take a core line", deviceVersionLine, core + "\n", "", false},
		{"device only a notice", deviceVersionLine, notice + "\n", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := findVersionLine(tc.output, tc.pattern)
			if got != tc.want || ok != tc.wantOK {
				t.Errorf("findVersionLine(%q) = %q, %v; want %q, %v", tc.output, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}
