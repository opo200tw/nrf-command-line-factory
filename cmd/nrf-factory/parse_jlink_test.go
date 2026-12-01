package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseJLinkSerialsRejectsInputWithoutJSONLines(t *testing.T) {
	cases := map[string]string{
		"empty":        "",
		"blank lines":  "\n   \n\t\r\n",
		"plain text":   "Error: no devices found\nretrying...\n",
		"broken json":  `{"type":"info","data":{"devices":[` + "\n" + `{"type":`,
		"json scalars": "[1,2,3]\n\"devices\"\n42\n",
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			serials, err := parseJLinkSerials([]byte(input))
			if err == nil || !strings.Contains(err.Error(), "未回傳可解析的 JSON Lines") {
				t.Fatalf("err = %v, want the no-parsable-JSON error", err)
			}
			if serials != nil {
				t.Errorf("serials = %v, want nil", serials)
			}
		})
	}
}

func TestParseJLinkSerialsIgnoresNonJLinkEntries(t *testing.T) {
	t.Run("mixed", func(t *testing.T) {
		input := strings.Join([]string{
			"nrfutil banner line",
			`{"type":"info","data":{"devices":[{"serialNumber":"FAKE-UART-0001","traits":{"jlink":false}},{"serialNumber":"","traits":{"jlink":true}},{"serialNumber":"FAKE-JLINK-0002","traits":{"jlink":true}}]}}`,
			`{"type":"info","data":{"devices":[{"serialNumber":"FAKE-DONGLE-0003","traits":{}}]}}`,
			`not json either`,
		}, "\n")
		serials, err := parseJLinkSerials([]byte(input))
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"FAKE-JLINK-0002"}; !reflect.DeepEqual(serials, want) {
			t.Fatalf("serials = %v, want %v", serials, want)
		}
	})

	t.Run("only non-jlink devices", func(t *testing.T) {
		input := `{"type":"info","data":{"devices":[{"serialNumber":"FAKE-UART-0001","traits":{"jlink":false}},{"serialNumber":"FAKE-DONGLE-0003","traits":{}}]}}` + "\n"
		serials, err := parseJLinkSerials([]byte(input))
		if err != nil {
			t.Fatal(err)
		}
		if len(serials) != 0 {
			t.Fatalf("serials = %v, want none", serials)
		}
	})
}
