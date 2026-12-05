package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"hash/crc32"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

var demoCRC = crcParams{width: 16, poly: 0x1021, init: 0xFFFF}

// demoTemplate follows the invented demo-earbud layout of flash-06 design 4.2:
// 20 bytes, serial at 6 (3 bytes), side at 13, checksum at 18 over bytes 0-17.
func demoTemplate() []byte {
	t := []byte{
		0xD0, 0xD1, 0xD2, 0xD3, 0xD4, 0xD5,
		0x00, 0x00, 0x2A,
		0xE0, 0xE1, 0xE2, 0xE3,
		0x01,
		0xF0, 0xF1, 0xF2, 0xF3,
		0x00, 0x00,
	}
	putIdentityUint(t[18:20], uint64(demoCRC.compute(t[:18])), true)
	return t
}

func demoIdentity() map[string]any {
	return map[string]any{
		"address":   "0x000FE000",
		"template":  hex.EncodeToString(demoTemplate()),
		"serial":    map[string]any{"offset": 6, "length": 3, "encoding": "uint-be"},
		"sideField": map[string]any{"offset": 13, "left": "01", "right": "02"},
		"checksum": map[string]any{
			"offset": 18, "length": 2, "byteOrder": "little",
			"cover": map[string]any{"offset": 0, "length": 18},
			"width": 16, "poly": "0x1021", "init": "0xFFFF",
			"refin": false, "refout": false, "xorout": "0x0000",
		},
	}
}

func identityJSON(t *testing.T, edit func(m map[string]any)) json.RawMessage {
	t.Helper()
	m := demoIdentity()
	if edit != nil {
		edit(m)
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func identitySub(m map[string]any, key string) map[string]any {
	return m[key].(map[string]any)
}

// identitySignTemplate writes b as the template after filling its checksum
// field from the checksum settings already in m.
func identitySignTemplate(t *testing.T, m map[string]any, b []byte) {
	t.Helper()
	c := identitySub(m, "checksum")
	cover := identitySub(c, "cover")
	hexValue := func(key string) uint32 {
		v, ok := parseSideAddress(c[key].(string))
		if !ok {
			t.Fatalf("checksum.%s = %v", key, c[key])
		}
		return v
	}
	p := crcParams{
		width: c["width"].(int), poly: hexValue("poly"), init: hexValue("init"),
		refin: c["refin"].(bool), refout: c["refout"].(bool), xorout: hexValue("xorout"),
	}
	offset, length := c["offset"].(int), c["length"].(int)
	coverOffset, coverLength := cover["offset"].(int), cover["length"].(int)
	putIdentityUint(b[offset:offset+length], uint64(p.compute(b[coverOffset:coverOffset+coverLength])), c["byteOrder"] == "little")
	m["template"] = hex.EncodeToString(b)
}

func mustIdentitySpec(t *testing.T, edit func(m map[string]any)) *identitySpec {
	t.Helper()
	spec, reason := parseIdentity(identityJSON(t, edit), true)
	if reason != "" || spec == nil {
		t.Fatalf("identity rejected: %q", reason)
	}
	return spec
}

func mustDemoSpec(t *testing.T) *identitySpec {
	t.Helper()
	return mustIdentitySpec(t, nil)
}

// identityWideSerialSpec puts the serial at offset 1 with the given length,
// zeroing the template bytes it covers.
func identityWideSerialSpec(t *testing.T, length int, encoding string) *identitySpec {
	t.Helper()
	return mustIdentitySpec(t, func(m map[string]any) {
		b := demoTemplate()
		for i := 1; i <= length; i++ {
			b[i] = 0
		}
		identitySub(m, "serial")["offset"] = 1
		identitySub(m, "serial")["length"] = length
		identitySub(m, "serial")["encoding"] = encoding
		identitySignTemplate(t, m, b)
	})
}

func withTemplate(edit func(b []byte)) func(m map[string]any) {
	return func(m map[string]any) {
		b := demoTemplate()
		edit(b)
		m["template"] = hex.EncodeToString(b)
	}
}

func TestParseIdentityAbsentOrNull(t *testing.T) {
	for _, raw := range []string{"", "null"} {
		spec, reason := parseIdentity(json.RawMessage(raw), false)
		if spec != nil || reason != "" {
			t.Errorf("parseIdentity(%q) = %v, %q; want nil, \"\"", raw, spec, reason)
		}
	}
}

func TestParseIdentityAcceptsDemo(t *testing.T) {
	spec := mustDemoSpec(t)
	if spec.address != 0x000FE000 || len(spec.template) != 20 {
		t.Fatalf("address = %#x, template length = %d", spec.address, len(spec.template))
	}
	if spec.serialOffset != 6 || spec.serialLength != 3 || spec.serialLittle {
		t.Errorf("serial = %d/%d little=%v", spec.serialOffset, spec.serialLength, spec.serialLittle)
	}
	if spec.sideOffset != 13 || !bytes.Equal(spec.left, []byte{1}) || !bytes.Equal(spec.right, []byte{2}) {
		t.Errorf("side = %d %x %x", spec.sideOffset, spec.left, spec.right)
	}
	if spec.checksum != (identityChecksum{offset: 18, length: 2, little: true, coverOffset: 0, coverLength: 18, crc: demoCRC}) {
		t.Errorf("checksum = %+v", spec.checksum)
	}
}

func TestParseIdentityAcceptsBoundaries(t *testing.T) {
	cases := []struct {
		name  string
		edit  func(m map[string]any)
		check func(t *testing.T, spec *identitySpec)
	}{
		{"record ends at the top of the 32-bit space", func(m map[string]any) { m["address"] = "0xFFFFFFEC" }, func(t *testing.T, spec *identitySpec) {
			if spec.address != 0xFFFFFFEC {
				t.Errorf("address = %#x", spec.address)
			}
		}},
		{"template of 256 bytes", func(m map[string]any) {
			b := append(demoTemplate(), make([]byte, 236)...)
			m["template"] = hex.EncodeToString(b)
		}, func(t *testing.T, spec *identitySpec) {
			if len(spec.template) != 256 {
				t.Errorf("template length = %d", len(spec.template))
			}
		}},
		{"checksum width 1", func(m map[string]any) {
			c := identitySub(m, "checksum")
			c["width"], c["length"], c["poly"], c["init"], c["xorout"] = 1, 1, "0x1", "0x1", "0x0"
			identitySignTemplate(t, m, demoTemplate())
		}, func(t *testing.T, spec *identitySpec) {
			if spec.checksum.crc.width != 1 || spec.checksum.length != 1 {
				t.Errorf("checksum = %+v", spec.checksum)
			}
		}},
		{"checksum width 32", func(m map[string]any) {
			c := identitySub(m, "checksum")
			c["width"], c["length"], c["offset"] = 32, 4, 16
			c["poly"], c["init"], c["xorout"] = "0x04C11DB7", "0xFFFFFFFF", "0xFFFFFFFF"
			c["refin"], c["refout"] = true, true
			identitySub(c, "cover")["length"] = 16
			identitySignTemplate(t, m, demoTemplate())
		}, func(t *testing.T, spec *identitySpec) {
			if spec.checksum.crc.width != 32 || spec.checksum.length != 4 {
				t.Errorf("checksum = %+v", spec.checksum)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			spec, reason := parseIdentity(identityJSON(t, c.edit), true)
			if reason != "" || spec == nil {
				t.Fatalf("rejected: %q", reason)
			}
			c.check(t, spec)
			_, record, err := spec.buildRecord(1021, "R")
			if err != nil {
				t.Fatal(err)
			}
			got, err := spec.parseRecord(record)
			if err != nil || got != (identityReadback{1021, true, "R", true, true}) {
				t.Fatalf("parseRecord = %+v, %v", got, err)
			}
		})
	}
}

func TestParseIdentityRejects(t *testing.T) {
	cases := []struct {
		name   string
		raw    json.RawMessage
		noSide bool
		edit   func(m map[string]any)
		reason string
	}{
		{name: "not an object", raw: json.RawMessage(`"0x000FE000"`), reason: identityInvalid},
		{name: "unknown field", edit: func(m map[string]any) { m["extra"] = 1 }, reason: identityInvalid},
		{name: "unknown nested field", edit: func(m map[string]any) { identitySub(m, "checksum")["reflect"] = true }, reason: identityInvalid},
		{name: "fractional offset", edit: func(m map[string]any) { identitySub(m, "serial")["offset"] = 6.5 }, reason: identityTypeBad("serial.offset")},
		{name: "unknown key under cover", edit: func(m map[string]any) { identitySub(identitySub(m, "checksum"), "cover")["end"] = 18 }, reason: identityInvalid},
		{name: "address in upper case", edit: func(m map[string]any) { m["ADDRESS"] = m["address"]; delete(m, "address") }, reason: identityInvalid},
		{name: "serial key with a folding character", edit: func(m map[string]any) { m["ſerial"] = m["serial"]; delete(m, "serial") }, reason: identityInvalid},
		{name: "serial field in another case", edit: func(m map[string]any) { s := identitySub(m, "serial"); s["Offset"] = s["offset"]; delete(s, "offset") }, reason: identityInvalid},
		{name: "sideField field in another case", edit: func(m map[string]any) { s := identitySub(m, "sideField"); s["LEFT"] = s["left"]; delete(s, "left") }, reason: identityInvalid},
		{name: "checksum field in another case", edit: func(m map[string]any) { c := identitySub(m, "checksum"); c["refIn"] = c["refin"]; delete(c, "refin") }, reason: identityInvalid},
		{name: "cover field with a folding character", edit: func(m map[string]any) {
			c := identitySub(identitySub(m, "checksum"), "cover")
			c["offſet"] = c["offset"]
			delete(c, "offset")
		}, reason: identityInvalid},
		{name: "checksum key with the Kelvin sign", edit: func(m map[string]any) { m["checKsum"] = m["checksum"]; delete(m, "checksum") }, reason: identityInvalid},
		{name: "sideField of the wrong type", edit: func(m map[string]any) { m["sideField"] = "01" }, reason: identityTypeBad("sideField")},
		{name: "no side rules", noSide: true, reason: identityNeedsSide},

		{name: "address missing", edit: func(m map[string]any) { delete(m, "address") }, reason: "identity 缺少 address"},
		{name: "address without 0x", edit: func(m map[string]any) { m["address"] = "000FE000" }, reason: identityAddressBad},
		{name: "address beyond 32 bits", edit: func(m map[string]any) { m["address"] = "0x100000000" }, reason: identityAddressBad},
		{name: "record one byte past the 32-bit space", edit: func(m map[string]any) { m["address"] = "0xFFFFFFED" }, reason: identityAddressOverflow},
		{name: "template missing", edit: func(m map[string]any) { delete(m, "template") }, reason: "identity 缺少 template"},
		{name: "template not hex", edit: func(m map[string]any) { m["template"] = "zz" }, reason: identityTemplateBad},
		{name: "template empty", edit: func(m map[string]any) { m["template"] = "" }, reason: identityTemplateBad},
		{name: "template over 256 bytes", edit: func(m map[string]any) { m["template"] = strings.Repeat("00", 257) }, reason: identityTemplateBad},

		{name: "serial missing", edit: func(m map[string]any) { delete(m, "serial") }, reason: "identity 缺少 serial"},
		{name: "serial offset missing", edit: func(m map[string]any) { delete(identitySub(m, "serial"), "offset") }, reason: "identity 缺少 serial.offset"},
		{name: "serial length missing", edit: func(m map[string]any) { delete(identitySub(m, "serial"), "length") }, reason: "identity 缺少 serial.length"},
		{name: "serial length zero", edit: func(m map[string]any) { identitySub(m, "serial")["length"] = 0 }, reason: "identity 的 serial.length 必須是 1 到 8"},
		{name: "serial length nine", edit: func(m map[string]any) { identitySub(m, "serial")["length"] = 9 }, reason: "identity 的 serial.length 必須是 1 到 8"},
		{name: "serial offset negative", edit: func(m map[string]any) { identitySub(m, "serial")["offset"] = -1 }, reason: "identity 的 serial 超出 template"},
		{name: "serial past template end", edit: func(m map[string]any) { identitySub(m, "serial")["offset"] = 18 }, reason: "identity 的 serial 超出 template"},
		{name: "serial encoding missing", edit: func(m map[string]any) { delete(identitySub(m, "serial"), "encoding") }, reason: "identity 缺少 serial.encoding"},
		{name: "serial encoding unknown", edit: func(m map[string]any) { identitySub(m, "serial")["encoding"] = "bcd" }, reason: identityEncodingBad},

		{name: "sideField missing", edit: func(m map[string]any) { delete(m, "sideField") }, reason: "identity 缺少 sideField"},
		{name: "sideField offset missing", edit: func(m map[string]any) { delete(identitySub(m, "sideField"), "offset") }, reason: "identity 缺少 sideField.offset"},
		{name: "sideField left missing", edit: func(m map[string]any) { delete(identitySub(m, "sideField"), "left") }, reason: "identity 缺少 sideField.left"},
		{name: "sideField right missing", edit: func(m map[string]any) { delete(identitySub(m, "sideField"), "right") }, reason: "identity 缺少 sideField.right"},
		{name: "sideField left not hex", edit: func(m map[string]any) { identitySub(m, "sideField")["left"] = "L" }, reason: identitySideHexBad},
		{name: "sideField right empty", edit: func(m map[string]any) { identitySub(m, "sideField")["right"] = "" }, reason: identitySideHexBad},
		{name: "sideField lengths differ", edit: func(m map[string]any) { identitySub(m, "sideField")["right"] = "0202" }, reason: identitySideLengthBad},
		{name: "sideField left equals right", edit: func(m map[string]any) { identitySub(m, "sideField")["right"] = "01" }, reason: identitySideSame},
		{name: "sideField past template end", edit: func(m map[string]any) { identitySub(m, "sideField")["offset"] = 20 }, reason: "identity 的 sideField 超出 template"},
		{name: "sideField offset negative", edit: func(m map[string]any) { identitySub(m, "sideField")["offset"] = -1 }, reason: "identity 的 sideField 超出 template"},

		{name: "checksum missing", edit: func(m map[string]any) { delete(m, "checksum") }, reason: "identity 缺少 checksum"},
		{name: "checksum width missing", edit: func(m map[string]any) { delete(identitySub(m, "checksum"), "width") }, reason: "identity 缺少 checksum.width"},
		{name: "checksum width zero", edit: func(m map[string]any) { identitySub(m, "checksum")["width"] = 0 }, reason: identityWidthBad},
		{name: "checksum width 33", edit: func(m map[string]any) { identitySub(m, "checksum")["width"] = 33 }, reason: identityWidthBad},
		{name: "checksum offset missing", edit: func(m map[string]any) { delete(identitySub(m, "checksum"), "offset") }, reason: "identity 缺少 checksum.offset"},
		{name: "checksum length five", edit: func(m map[string]any) { identitySub(m, "checksum")["length"] = 5 }, reason: "identity 的 checksum.length 必須是 1 到 4"},
		{name: "checksum past template end", edit: func(m map[string]any) { identitySub(m, "checksum")["offset"] = 19 }, reason: "identity 的 checksum 超出 template"},
		{name: "checksum length not width", edit: func(m map[string]any) { identitySub(m, "checksum")["length"] = 1 }, reason: identityChecksumLenBad},
		{name: "checksum byteOrder missing", edit: func(m map[string]any) { delete(identitySub(m, "checksum"), "byteOrder") }, reason: "identity 缺少 checksum.byteOrder"},
		{name: "checksum byteOrder unknown", edit: func(m map[string]any) { identitySub(m, "checksum")["byteOrder"] = "middle" }, reason: identityByteOrderBad},
		{name: "checksum cover missing", edit: func(m map[string]any) { delete(identitySub(m, "checksum"), "cover") }, reason: "identity 缺少 checksum.cover"},
		{name: "checksum cover length missing", edit: func(m map[string]any) { delete(identitySub(identitySub(m, "checksum"), "cover"), "length") }, reason: "identity 缺少 checksum.cover.length"},
		{name: "checksum cover empty", edit: func(m map[string]any) { identitySub(identitySub(m, "checksum"), "cover")["length"] = 0 }, reason: "identity 的 checksum.cover.length 必須是 1 到 20"},
		{name: "checksum cover past template end", edit: func(m map[string]any) { identitySub(identitySub(m, "checksum"), "cover")["offset"] = 3 }, reason: "identity 的 checksum.cover 超出 template"},
		{name: "checksum poly missing", edit: func(m map[string]any) { delete(identitySub(m, "checksum"), "poly") }, reason: "identity 缺少 checksum.poly"},
		{name: "checksum poly zero", edit: func(m map[string]any) { identitySub(m, "checksum")["poly"] = "0x0" }, reason: identityPolyBad},
		{name: "checksum poly wider than width", edit: func(m map[string]any) { identitySub(m, "checksum")["poly"] = "0x11021" }, reason: identityPolyBad},
		{name: "checksum poly decimal", edit: func(m map[string]any) { identitySub(m, "checksum")["poly"] = "4129" }, reason: identityPolyBad},
		{name: "checksum init missing", edit: func(m map[string]any) { delete(identitySub(m, "checksum"), "init") }, reason: "identity 缺少 checksum.init"},
		{name: "checksum init wider than width", edit: func(m map[string]any) { identitySub(m, "checksum")["init"] = "0x10000" }, reason: identityInitBad},
		{name: "checksum xorout missing", edit: func(m map[string]any) { delete(identitySub(m, "checksum"), "xorout") }, reason: "identity 缺少 checksum.xorout"},
		{name: "checksum xorout wider than width", edit: func(m map[string]any) { identitySub(m, "checksum")["xorout"] = "0x10000" }, reason: identityXoroutBad},
		{name: "checksum refin missing", edit: func(m map[string]any) { delete(identitySub(m, "checksum"), "refin") }, reason: "identity 缺少 checksum.refin"},
		{name: "checksum refout missing", edit: func(m map[string]any) { delete(identitySub(m, "checksum"), "refout") }, reason: "identity 缺少 checksum.refout"},
		{name: "checksum inside its cover", edit: func(m map[string]any) { identitySub(identitySub(m, "checksum"), "cover")["length"] = 20 }, reason: identityChecksumCovered},
		{name: "checksum straddles cover end", edit: func(m map[string]any) {
			identitySub(m, "checksum")["offset"] = 17
			identitySub(identitySub(m, "checksum"), "cover")["length"] = 18
		}, reason: identityChecksumCovered},

		{name: "serial overlaps sideField", edit: func(m map[string]any) { identitySub(m, "sideField")["offset"] = 8 }, reason: identityOverlap("serial", "sideField")},
		{name: "serial overlaps checksum", edit: func(m map[string]any) { identitySub(m, "serial")["offset"] = 17 }, reason: identityOverlap("serial", "checksum")},
		{name: "sideField overlaps checksum", edit: func(m map[string]any) { identitySub(m, "sideField")["offset"] = 19 }, reason: identityOverlap("sideField", "checksum")},

		{name: "template checksum wrong", edit: withTemplate(func(b []byte) { b[18] ^= 0xFF }), reason: identityTemplateCRCBad},
		{name: "template checksum params wrong", edit: func(m map[string]any) { identitySub(m, "checksum")["init"] = "0x0000" }, reason: identityTemplateCRCBad},
		{name: "template side neither", edit: func(m map[string]any) {
			b := demoTemplate()
			b[13] = 0x03
			identitySignTemplate(t, m, b)
		}, reason: identityTemplateSideBad},
		{name: "template serial above 2^53-1", edit: func(m map[string]any) {
			b := demoTemplate()
			putIdentityUint(b[0:8], 1<<53, true)
			identitySub(m, "serial")["offset"] = 0
			identitySub(m, "serial")["length"] = 8
			identitySub(m, "serial")["encoding"] = "uint-le"
			identitySignTemplate(t, m, b)
		}, reason: identityTemplateSerial},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			raw := c.raw
			if raw == nil {
				raw = identityJSON(t, c.edit)
			}
			spec, reason := parseIdentity(raw, !c.noSide)
			if spec != nil || reason != c.reason {
				t.Fatalf("parseIdentity = %v, %q; want nil, %q", spec, reason, c.reason)
			}
		})
	}
}

func TestBuildRecordDemoLiteral(t *testing.T) {
	address, record, err := mustDemoSpec(t).buildRecord(1021, "L")
	if err != nil {
		t.Fatal(err)
	}
	want, _ := hex.DecodeString("d0d1d2d3d4d50003fde0e1e2e301f0f1f2f35c2a")
	if address != 0x000FE000 || !bytes.Equal(record, want) {
		t.Fatalf("buildRecord = %#x %x, want 0xfe000 %x", address, record, want)
	}
}

func TestBuildRecordRoundTrip(t *testing.T) {
	spec := mustDemoSpec(t)
	original := bytes.Clone(spec.template)
	cases := []struct {
		serial uint64
		side   string
	}{
		{0, "L"}, {1021, "L"}, {1021, "R"}, {1<<24 - 1, "R"},
	}
	var previous []byte
	for _, c := range cases {
		address, record, err := spec.buildRecord(c.serial, c.side)
		if err != nil {
			t.Fatalf("buildRecord(%d, %s): %v", c.serial, c.side, err)
		}
		if address != 0x000FE000 || len(record) != len(original) {
			t.Fatalf("address = %#x, length = %d", address, len(record))
		}
		got, err := spec.parseRecord(record)
		if err != nil {
			t.Fatal(err)
		}
		want := identityReadback{serial: c.serial, serialOK: true, side: c.side, checksumOK: true, templateOK: true}
		if got != want {
			t.Errorf("parseRecord = %+v, want %+v", got, want)
		}
		for i := range record {
			inField := (i >= 6 && i < 9) || i == 13 || i >= 18
			if !inField && record[i] != original[i] {
				t.Errorf("serial %d %s: byte %d changed outside the fill points", c.serial, c.side, i)
			}
		}
		if previous != nil && &previous[0] == &record[0] {
			t.Error("records share backing storage")
		}
		previous = record
	}
	if !bytes.Equal(spec.template, original) {
		t.Error("buildRecord modified the template")
	}
}

func TestBuildRecordMultiByteSide(t *testing.T) {
	spec := mustIdentitySpec(t, func(m map[string]any) {
		b := demoTemplate()
		copy(b[13:16], []byte{0xA1, 0xA2, 0xA3})
		identitySub(m, "sideField")["left"] = "A1A2A3"
		identitySub(m, "sideField")["right"] = "B1B2B3"
		identitySignTemplate(t, m, b)
	})
	for side, want := range map[string][]byte{"L": {0xA1, 0xA2, 0xA3}, "R": {0xB1, 0xB2, 0xB3}} {
		_, record, err := spec.buildRecord(77, side)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(record[13:16], want) {
			t.Errorf("%s side bytes = %x, want %x", side, record[13:16], want)
		}
		got, err := spec.parseRecord(record)
		if err != nil || got != (identityReadback{77, true, side, true, true}) {
			t.Errorf("%s parseRecord = %+v, %v", side, got, err)
		}
	}
}

func TestBuildRecordEncodings(t *testing.T) {
	cases := []struct {
		name      string
		encoding  string
		byteOrder string
		serial    []byte
	}{
		{"uint-be", "uint-be", "little", []byte{0x0A, 0x0B, 0x0C}},
		{"uint-le", "uint-le", "big", []byte{0x0C, 0x0B, 0x0A}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			spec := mustIdentitySpec(t, func(m map[string]any) {
				identitySub(m, "serial")["encoding"] = c.encoding
				identitySub(m, "checksum")["byteOrder"] = c.byteOrder
				identitySignTemplate(t, m, demoTemplate())
			})
			_, record, err := spec.buildRecord(0x0A0B0C, "R")
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(record[6:9], c.serial) {
				t.Errorf("serial bytes = %x, want %x", record[6:9], c.serial)
			}
			crc := demoCRC.compute(record[:18])
			want := []byte{byte(crc >> 8), byte(crc)}
			if c.byteOrder == "little" {
				want = []byte{byte(crc), byte(crc >> 8)}
			}
			if !bytes.Equal(record[18:20], want) {
				t.Errorf("checksum bytes = %x, want %x", record[18:20], want)
			}
		})
	}
}

func TestBuildRecordSerialLimit(t *testing.T) {
	for _, length := range []int{7, 8} {
		spec := identityWideSerialSpec(t, length, "uint-be")
		if _, _, err := spec.buildRecord(identitySerialLimit, "R"); err != nil {
			t.Errorf("length %d, serial 2^53-1: %v", length, err)
		}
		if _, _, err := spec.buildRecord(identitySerialLimit+1, "R"); err != errIdentitySerialRange {
			t.Errorf("length %d, serial 2^53: err = %v", length, err)
		}
	}
}

func TestBuildRecordRejects(t *testing.T) {
	spec := mustDemoSpec(t)
	cases := []struct {
		name   string
		serial uint64
		side   string
		err    error
	}{
		{"serial above 3-byte field", 1 << 24, "L", errIdentitySerialRange},
		{"empty side", 1, "", errIdentitySide},
		{"lowercase side", 1, "l", errIdentitySide},
		{"unknown side", 1, "X", errIdentitySide},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, record, err := spec.buildRecord(c.serial, c.side)
			if err != c.err || record != nil {
				t.Fatalf("buildRecord = %x, %v; want nil, %v", record, err, c.err)
			}
		})
	}
}

func TestParseRecord(t *testing.T) {
	spec := mustDemoSpec(t)
	_, good, err := spec.buildRecord(1021, "L")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		edit func(b []byte) []byte
		want identityReadback
		err  error
	}{
		{"matches", func(b []byte) []byte { return b }, identityReadback{1021, true, "L", true, true}, nil},
		{"checksum byte flipped", func(b []byte) []byte { b[19] ^= 0x01; return b }, identityReadback{1021, true, "L", false, true}, nil},
		{"covered fixed byte flipped", func(b []byte) []byte { b[0] ^= 0x80; return b }, identityReadback{1021, true, "L", false, false}, nil},
		{"serial changed", func(b []byte) []byte { b[8]++; return b }, identityReadback{1022, true, "L", false, true}, nil},
		{"side changed to R", func(b []byte) []byte { b[13] = 0x02; return b }, identityReadback{1021, true, "R", false, true}, nil},
		{"side matches neither", func(b []byte) []byte { b[13] = 0xFF; return b }, identityReadback{1021, true, "", false, true}, nil},
		{"erased flash", func(b []byte) []byte { return bytes.Repeat([]byte{0xFF}, len(b)) }, identityReadback{1<<24 - 1, true, "", false, false}, nil},
		{"short", func(b []byte) []byte { return b[:19] }, identityReadback{}, errIdentityLength},
		{"long", func(b []byte) []byte { return append(b, 0) }, identityReadback{}, errIdentityLength},
		{"empty", func(b []byte) []byte { return nil }, identityReadback{}, errIdentityLength},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := spec.parseRecord(c.edit(bytes.Clone(good)))
			if got != c.want || err != c.err {
				t.Fatalf("parseRecord = %+v, %v; want %+v, %v", got, err, c.want, c.err)
			}
		})
	}
}

func TestParseRecordUncoveredFixedByte(t *testing.T) {
	spec := mustIdentitySpec(t, func(m map[string]any) {
		identitySub(identitySub(m, "checksum"), "cover")["length"] = 17
		identitySignTemplate(t, m, demoTemplate())
	})
	_, record, err := spec.buildRecord(1021, "R")
	if err != nil {
		t.Fatal(err)
	}
	record[17] ^= 0x01
	got, err := spec.parseRecord(record)
	if want := (identityReadback{1021, true, "R", true, false}); err != nil || got != want {
		t.Fatalf("parseRecord = %+v, %v; want %+v", got, err, want)
	}
}

func TestParseRecordSerialAboveLimit(t *testing.T) {
	spec := identityWideSerialSpec(t, 8, "uint-le")
	_, record, err := spec.buildRecord(identitySerialLimit, "L")
	if err != nil {
		t.Fatal(err)
	}
	putIdentityUint(record[1:9], 1<<53, true)
	putIdentityUint(record[18:20], uint64(demoCRC.compute(record[:18])), true)
	got, err := spec.parseRecord(record)
	if err != nil {
		t.Fatal(err)
	}
	if want := (identityReadback{1 << 53, false, "L", true, true}); got != want {
		t.Fatalf("parseRecord = %+v, want %+v", got, want)
	}
}

// Check values are for the ASCII string "123456789" from the CRC RevEng
// catalogue (reveng.sourceforge.io/crc-catalogue).
func TestCRCCatalogueVectors(t *testing.T) {
	cases := []struct {
		name  string
		p     crcParams
		check uint32
	}{
		{"CRC-3/GSM", crcParams{width: 3, poly: 0x3, xorout: 0x7}, 0x4},
		{"CRC-5/USB", crcParams{width: 5, poly: 0x05, init: 0x1F, refin: true, refout: true, xorout: 0x1F}, 0x19},
		{"CRC-6/CDMA2000-A", crcParams{width: 6, poly: 0x27, init: 0x3F}, 0x0D},
		{"CRC-7/MMC", crcParams{width: 7, poly: 0x09}, 0x75},
		{"CRC-8/SMBUS", crcParams{width: 8, poly: 0x07}, 0xF4},
		{"CRC-12/UMTS", crcParams{width: 12, poly: 0x80F, refout: true}, 0xDAF},
		{"CRC-16/XMODEM", crcParams{width: 16, poly: 0x1021}, 0x31C3},
		{"CRC-16/IBM-3740", crcParams{width: 16, poly: 0x1021, init: 0xFFFF}, 0x29B1},
		{"CRC-16/GENIBUS", crcParams{width: 16, poly: 0x1021, init: 0xFFFF, xorout: 0xFFFF}, 0xD64E},
		{"CRC-16/ARC", crcParams{width: 16, poly: 0x8005, refin: true, refout: true}, 0xBB3D},
		{"CRC-16/KERMIT", crcParams{width: 16, poly: 0x1021, refin: true, refout: true}, 0x2189},
		{"CRC-16/MODBUS", crcParams{width: 16, poly: 0x8005, init: 0xFFFF, refin: true, refout: true}, 0x4B37},
		{"CRC-16/IBM-SDLC", crcParams{width: 16, poly: 0x1021, init: 0xFFFF, refin: true, refout: true, xorout: 0xFFFF}, 0x906E},
		{"CRC-16/RIELLO", crcParams{width: 16, poly: 0x1021, init: 0xB2AA, refin: true, refout: true}, 0x63D0},
		{"CRC-16/TMS37157", crcParams{width: 16, poly: 0x1021, init: 0x89EC, refin: true, refout: true}, 0x26B1},
		{"CRC-24/BLE", crcParams{width: 24, poly: 0x00065B, init: 0x555555, refin: true, refout: true}, 0xC25A56},
		{"CRC-32/MPEG-2", crcParams{width: 32, poly: 0x04C11DB7, init: 0xFFFFFFFF}, 0x0376E6E7},
		{"CRC-32/BZIP2", crcParams{width: 32, poly: 0x04C11DB7, init: 0xFFFFFFFF, xorout: 0xFFFFFFFF}, 0xFC891918},
		{"CRC-32/ISO-HDLC", crcParams{width: 32, poly: 0x04C11DB7, init: 0xFFFFFFFF, refin: true, refout: true, xorout: 0xFFFFFFFF}, 0xCBF43926},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.compute([]byte("123456789")); got != c.check {
				t.Fatalf("check = %#x, want %#x", got, c.check)
			}
		})
	}
}

func TestCRCMatchesHashCRC32(t *testing.T) {
	p := crcParams{width: 32, poly: 0x04C11DB7, init: 0xFFFFFFFF, refin: true, refout: true, xorout: 0xFFFFFFFF}
	rng := rand.New(rand.NewSource(1))
	for n := 0; n <= 300; n += 7 {
		data := make([]byte, n)
		rng.Read(data)
		if got, want := p.compute(data), crc32.ChecksumIEEE(data); got != want {
			t.Fatalf("length %d: compute = %#x, hash/crc32 = %#x", n, got, want)
		}
	}
}

// crcLongDivision is an independent reference for the Rocksoft model: the
// message bits (each byte reversed when refin) followed by width zero bits,
// with init XORed into the leading width bits, divided by x^width + poly.
func crcLongDivision(p crcParams, data []byte) uint32 {
	var stream []byte
	for _, b := range data {
		for i := 0; i < 8; i++ {
			shift := 7 - i
			if p.refin {
				shift = i
			}
			stream = append(stream, b>>shift&1)
		}
	}
	n := len(stream)
	stream = append(stream, make([]byte, p.width)...)
	for i := 0; i < p.width; i++ {
		stream[i] ^= byte(p.init >> (p.width - 1 - i) & 1)
	}
	for i := 0; i < n; i++ {
		if stream[i] == 0 {
			continue
		}
		stream[i] = 0
		for j := 0; j < p.width; j++ {
			stream[i+1+j] ^= byte(p.poly >> (p.width - 1 - j) & 1)
		}
	}
	var r uint32
	for j := 0; j < p.width; j++ {
		bit := uint32(stream[n+j])
		if p.refout {
			r |= bit << j
		} else {
			r |= bit << (p.width - 1 - j)
		}
	}
	return r ^ p.xorout
}

func TestCRCMatchesLongDivision(t *testing.T) {
	rng := rand.New(rand.NewSource(20261203))
	for i := 0; i < 5000; i++ {
		width := 1 + rng.Intn(32)
		mask := uint32(1<<width - 1)
		p := crcParams{
			width: width, poly: rng.Uint32() & mask, init: rng.Uint32() & mask,
			refin: i&1 != 0, refout: i&2 != 0, xorout: rng.Uint32() & mask,
		}
		data := make([]byte, rng.Intn(40))
		rng.Read(data)
		if got, want := p.compute(data), crcLongDivision(p, data); got != want {
			t.Fatalf("%+v data %x: compute = %#x, long division = %#x", p, data, got, want)
		}
	}
}

const identityProfileSide = `"side":{"rules":[{"type":"text","left":"SIDE=L","right":"SIDE=R"}]}`

func identityProfile(name, identity string) string {
	return `{"schema":1,"name":"` + name + `",` + identityProfileSide + `,"identity":` + identity + `}`
}

func TestLoadProjectsReadsIdentity(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, "demo-earbud", identityProfile("Demo", string(identityJSON(t, nil))))
	writeProject(t, root, "null-identity", identityProfile("Null", "null"))
	projects, warnings := loadProjects(root)
	if len(warnings) != 0 || len(projects) != 2 {
		t.Fatalf("projects = %+v, warnings = %q", projects, warnings)
	}
	if got, want := projects[0].identity, mustDemoSpec(t); got == nil || !reflect.DeepEqual(got, want) {
		t.Errorf("identity = %+v, want %+v", got, want)
	}
	if projects[1].id != "null-identity" || projects[1].identity != nil {
		t.Errorf("null identity loaded as %+v", projects[1])
	}
}

func TestLoadProjectsIdentityExampleProfile(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "examples", "project.identity.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	writeProject(t, root, "example", string(data))
	projects, warnings := loadProjects(root)
	if len(warnings) != 0 || len(projects) != 1 || projects[0].identity == nil || len(projects[0].side) != 1 {
		t.Fatalf("projects = %+v, warnings = %q", projects, warnings)
	}
	spec := projects[0].identity
	if spec.address != 0x000FE000 || len(spec.template) != 20 || spec.serialMax() != 1<<24-1 {
		t.Errorf("identity = %+v", spec)
	}
}

func TestLoadProjectsSkipsInvalidIdentity(t *testing.T) {
	withEdit := func(edit func(m map[string]any)) string { return string(identityJSON(t, edit)) }
	cases := []struct {
		id      string
		content string
		reason  string
	}{
		{"no-side", `{"schema":1,"name":"NoSide","identity":` + withEdit(nil) + `}`, identityNeedsSide},
		{"not-object", identityProfile("Str", `"0x000FE000"`), identityInvalid},
		{"dup-key", identityProfile("Dup", strings.Replace(withEdit(nil), `"address":`, `"Address":"0x000FE000","address":`, 1)), "含有重複的欄位"},
		{"case-key", identityProfile("Case", withEdit(func(m map[string]any) {
			s := identitySub(m, "serial")
			s["Encoding"] = s["encoding"]
			delete(s, "encoding")
		})), identityInvalid},
		{"wrong-type", identityProfile("Typed", withEdit(func(m map[string]any) { identitySub(m, "serial")["offset"] = "6" })), identityTypeBad("serial.offset")},
		{"parse-reason", identityProfile("Template", withEdit(withTemplate(func(b []byte) { b[18] ^= 0xFF }))), identityTemplateCRCBad},
	}
	root := t.TempDir()
	writeProject(t, root, "good", identityProfile("Good", withEdit(nil)))
	for _, c := range cases {
		writeProject(t, root, c.id, c.content)
	}
	projects, warnings := loadProjects(root)
	if len(projects) != 1 || projects[0].id != "good" || projects[0].identity == nil {
		t.Fatalf("projects = %+v", projects)
	}
	if len(warnings) != len(cases) {
		t.Fatalf("got %d warnings, want %d: %q", len(warnings), len(cases), warnings)
	}
	for _, c := range cases {
		if want := projectWarning(c.id, c.reason); !slices.Contains(warnings, want) {
			t.Errorf("no warning %q in %q", want, warnings)
		}
	}
}
