package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/bits"
	"strconv"
)

const (
	identityTemplateMaxBytes = 256
	identitySerialMaxBytes   = 8
	identityChecksumMaxBits  = 32
	// The UI holds serials as JavaScript numbers, exact only up to 2^53-1
	// (flash-06 design 4.3).
	identitySerialLimit = 1<<53 - 1

	serialEncodingUintLE = "uint-le"
	serialEncodingUintBE = "uint-be"
	byteOrderLittle      = "little"
	byteOrderBig         = "big"
)

var (
	errIdentitySerialRange = errors.New("流水號超出裝置識別紀錄可表示的範圍")
	errIdentitySide        = errors.New("側別必須是 L 或 R")
	errIdentityLength      = errors.New("讀回的長度與裝置識別紀錄不符")
)

type identitySpec struct {
	address      uint32
	template     []byte
	serialOffset int
	serialLength int
	serialLittle bool
	sideOffset   int
	left         []byte
	right        []byte
	checksum     identityChecksum
}

type identityChecksum struct {
	offset      int
	length      int
	little      bool
	coverOffset int
	coverLength int
	crc         crcParams
}

type crcParams struct {
	width  int
	poly   uint32
	init   uint32
	refin  bool
	refout bool
	xorout uint32
}

type identityReadback struct {
	serial   uint64
	serialOK bool
	// side is "" when the side field matches neither left nor right.
	side       string
	checksumOK bool
	templateOK bool
}

type identityFile struct {
	Address   *string               `json:"address"`
	Template  *string               `json:"template"`
	Serial    *identitySerialFile   `json:"serial"`
	SideField *identitySideFile     `json:"sideField"`
	Checksum  *identityChecksumFile `json:"checksum"`
}

type identitySerialFile struct {
	Offset   *int    `json:"offset"`
	Length   *int    `json:"length"`
	Encoding *string `json:"encoding"`
}

type identitySideFile struct {
	Offset *int    `json:"offset"`
	Left   *string `json:"left"`
	Right  *string `json:"right"`
}

type identityChecksumFile struct {
	Offset    *int               `json:"offset"`
	Length    *int               `json:"length"`
	ByteOrder *string            `json:"byteOrder"`
	Cover     *identityCoverFile `json:"cover"`
	Width     *int               `json:"width"`
	Poly      *string            `json:"poly"`
	Init      *string            `json:"init"`
	Refin     *bool              `json:"refin"`
	Refout    *bool              `json:"refout"`
	Xorout    *string            `json:"xorout"`
}

type identityCoverFile struct {
	Offset *int `json:"offset"`
	Length *int `json:"length"`
}

const (
	identityInvalid         = "identity 不合規定"
	identityNeedsSide       = "有 identity 時必須有 side 規則"
	identityAddressBad      = "identity 的 address 必須是 0x 開頭、32 位元以內的十六進位"
	identityTemplateBad     = "identity 的 template 必須是 1 到 256 個位元組的十六進位"
	identityAddressOverflow = "identity 的紀錄超出 32 位元位址範圍"
	identityEncodingBad     = "identity 的 serial.encoding 只能是 uint-le 或 uint-be"
	identitySideHexBad      = "identity 的 sideField.left 與 sideField.right 必須是十六進位位元組"
	identitySideLengthBad   = "identity 的 sideField.left 與 sideField.right 長度必須相同"
	identitySideSame        = "identity 的 sideField.left 與 sideField.right 不可相同"
	identityWidthBad        = "identity 的 checksum.width 必須是 1 到 32"
	identityChecksumLenBad  = "identity 的 checksum.length 必須等於 checksum.width 所需的位元組數"
	identityByteOrderBad    = "identity 的 checksum.byteOrder 只能是 little 或 big"
	identityPolyBad         = "identity 的 checksum.poly 必須是 0x 開頭的十六進位、不可為 0 且不超過 checksum.width"
	identityInitBad         = "identity 的 checksum.init 必須是 0x 開頭的十六進位且不超過 checksum.width"
	identityXoroutBad       = "identity 的 checksum.xorout 必須是 0x 開頭的十六進位且不超過 checksum.width"
	identityChecksumCovered = "identity 的 checksum 欄位不可落在 checksum.cover 範圍內"
	identityTemplateCRCBad  = "identity 的 template 與依 checksum 參數重算的檢查碼不符"
	identityTemplateSideBad = "identity 的 template 側別欄位不等於 sideField.left 或 sideField.right"
	identityTemplateSerial  = "identity 的 template 流水號超出可表示的範圍"
)

func identityMissing(name string) string {
	return "identity 缺少 " + name
}

func identityOverlap(a, b string) string {
	return "identity 的 " + a + " 與 " + b + " 重疊"
}

func identityTypeBad(field string) string {
	return "identity 的 " + field + " 型別不合規定"
}

type identityKeys map[string]identityKeys

// encoding/json matches field names by Unicode case folding, so "Address" or
// "ſerial" would load as address or serial; the top level of a profile is
// compared exactly, and so is every level of identity.
var identityAllowedKeys = identityKeys{
	"address":   nil,
	"template":  nil,
	"serial":    {"offset": nil, "length": nil, "encoding": nil},
	"sideField": {"offset": nil, "left": nil, "right": nil},
	"checksum": {
		"offset": nil, "length": nil, "byteOrder": nil, "cover": {"offset": nil, "length": nil},
		"width": nil, "poly": nil, "init": nil, "refin": nil, "refout": nil, "xorout": nil,
	},
}

// A value that is not an object is left to the decoder, which reports its
// type with the field path.
func (allowed identityKeys) exact(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return true
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return true
	}
	for key, value := range fields {
		nested, ok := allowed[key]
		if !ok {
			return false
		}
		if nested != nil && !nested.exact(value) {
			return false
		}
	}
	return true
}

// parseIdentity returns nil for an absent or null identity; reason is non-empty
// when identity is present but invalid, so the project must not load at all.
func parseIdentity(raw json.RawMessage, hasSideRules bool) (*identitySpec, string) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, ""
	}
	if !identityAllowedKeys.exact(raw) {
		return nil, identityInvalid
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var file identityFile
	if err := dec.Decode(&file); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) && typeErr.Field != "" {
			return nil, identityTypeBad(typeErr.Field)
		}
		return nil, identityInvalid
	}
	if !hasSideRules {
		return nil, identityNeedsSide
	}

	var spec identitySpec
	if file.Address == nil {
		return nil, identityMissing("address")
	}
	address, ok := parseSideAddress(*file.Address)
	if !ok {
		return nil, identityAddressBad
	}
	spec.address = address
	if file.Template == nil {
		return nil, identityMissing("template")
	}
	template, err := hex.DecodeString(*file.Template)
	if err != nil || len(template) < 1 || len(template) > identityTemplateMaxBytes {
		return nil, identityTemplateBad
	}
	if uint64(address)+uint64(len(template)) > 1<<32 {
		return nil, identityAddressOverflow
	}
	spec.template = template

	if reason := spec.parseSerial(file.Serial); reason != "" {
		return nil, reason
	}
	if reason := spec.parseSideField(file.SideField); reason != "" {
		return nil, reason
	}
	if reason := spec.parseChecksum(file.Checksum); reason != "" {
		return nil, reason
	}

	c := spec.checksum
	switch {
	case identityFieldsOverlap(spec.serialOffset, spec.serialLength, spec.sideOffset, len(spec.left)):
		return nil, identityOverlap("serial", "sideField")
	case identityFieldsOverlap(spec.serialOffset, spec.serialLength, c.offset, c.length):
		return nil, identityOverlap("serial", "checksum")
	case identityFieldsOverlap(spec.sideOffset, len(spec.left), c.offset, c.length):
		return nil, identityOverlap("sideField", "checksum")
	case identityFieldsOverlap(c.offset, c.length, c.coverOffset, c.coverLength):
		return nil, identityChecksumCovered
	}

	got, _ := spec.parseRecord(spec.template)
	switch {
	case !got.checksumOK:
		return nil, identityTemplateCRCBad
	case got.side == "":
		return nil, identityTemplateSideBad
	case !got.serialOK:
		return nil, identityTemplateSerial
	}
	return &spec, ""
}

func (spec *identitySpec) parseSerial(file *identitySerialFile) string {
	if file == nil {
		return identityMissing("serial")
	}
	offset, length, reason := identityRange("serial", file.Offset, file.Length, identitySerialMaxBytes, len(spec.template))
	if reason != "" {
		return reason
	}
	if file.Encoding == nil {
		return identityMissing("serial.encoding")
	}
	switch *file.Encoding {
	case serialEncodingUintLE:
		spec.serialLittle = true
	case serialEncodingUintBE:
		spec.serialLittle = false
	default:
		return identityEncodingBad
	}
	spec.serialOffset, spec.serialLength = offset, length
	return ""
}

func (spec *identitySpec) parseSideField(file *identitySideFile) string {
	if file == nil {
		return identityMissing("sideField")
	}
	if file.Offset == nil {
		return identityMissing("sideField.offset")
	}
	if file.Left == nil {
		return identityMissing("sideField.left")
	}
	if file.Right == nil {
		return identityMissing("sideField.right")
	}
	left, errLeft := hex.DecodeString(*file.Left)
	right, errRight := hex.DecodeString(*file.Right)
	if errLeft != nil || errRight != nil || len(left) < 1 || len(right) < 1 {
		return identitySideHexBad
	}
	if len(left) != len(right) {
		return identitySideLengthBad
	}
	if bytes.Equal(left, right) {
		return identitySideSame
	}
	if *file.Offset < 0 || *file.Offset > len(spec.template)-len(left) {
		return "identity 的 sideField 超出 template"
	}
	spec.sideOffset, spec.left, spec.right = *file.Offset, left, right
	return ""
}

func (spec *identitySpec) parseChecksum(file *identityChecksumFile) string {
	if file == nil {
		return identityMissing("checksum")
	}
	if file.Width == nil {
		return identityMissing("checksum.width")
	}
	width := *file.Width
	if width < 1 || width > identityChecksumMaxBits {
		return identityWidthBad
	}
	offset, length, reason := identityRange("checksum", file.Offset, file.Length, identityChecksumMaxBits/8, len(spec.template))
	if reason != "" {
		return reason
	}
	if length != (width+7)/8 {
		return identityChecksumLenBad
	}
	if file.ByteOrder == nil {
		return identityMissing("checksum.byteOrder")
	}
	var little bool
	switch *file.ByteOrder {
	case byteOrderLittle:
		little = true
	case byteOrderBig:
		little = false
	default:
		return identityByteOrderBad
	}
	if file.Cover == nil {
		return identityMissing("checksum.cover")
	}
	coverOffset, coverLength, reason := identityRange("checksum.cover", file.Cover.Offset, file.Cover.Length, len(spec.template), len(spec.template))
	if reason != "" {
		return reason
	}
	fields := []struct {
		name   string
		value  *string
		bad    string
		target *uint32
	}{
		{"checksum.poly", file.Poly, identityPolyBad, &spec.checksum.crc.poly},
		{"checksum.init", file.Init, identityInitBad, &spec.checksum.crc.init},
		{"checksum.xorout", file.Xorout, identityXoroutBad, &spec.checksum.crc.xorout},
	}
	for _, field := range fields {
		if field.value == nil {
			return identityMissing(field.name)
		}
		value, ok := parseSideAddress(*field.value)
		if !ok || uint64(value) >= 1<<width {
			return field.bad
		}
		*field.target = value
	}
	if spec.checksum.crc.poly == 0 {
		return identityPolyBad
	}
	if file.Refin == nil {
		return identityMissing("checksum.refin")
	}
	if file.Refout == nil {
		return identityMissing("checksum.refout")
	}
	spec.checksum.offset, spec.checksum.length, spec.checksum.little = offset, length, little
	spec.checksum.coverOffset, spec.checksum.coverLength = coverOffset, coverLength
	spec.checksum.crc.width = width
	spec.checksum.crc.refin, spec.checksum.crc.refout = *file.Refin, *file.Refout
	return ""
}

func identityRange(name string, offset, length *int, maxLength, templateLength int) (int, int, string) {
	if offset == nil {
		return 0, 0, identityMissing(name + ".offset")
	}
	if length == nil {
		return 0, 0, identityMissing(name + ".length")
	}
	if *length < 1 || *length > maxLength {
		return 0, 0, "identity 的 " + name + ".length 必須是 1 到 " + strconv.Itoa(maxLength)
	}
	if *offset < 0 || *offset > templateLength-*length {
		return 0, 0, "identity 的 " + name + " 超出 template"
	}
	return *offset, *length, ""
}

func identityFieldsOverlap(aOffset, aLength, bOffset, bLength int) bool {
	return aOffset < bOffset+bLength && bOffset < aOffset+aLength
}

func (spec *identitySpec) serialMax() uint64 {
	if spec.serialLength*8 >= 53 {
		return identitySerialLimit
	}
	return 1<<(8*spec.serialLength) - 1
}

func (spec *identitySpec) buildRecord(serial uint64, side string) (uint32, []byte, error) {
	if serial > spec.serialMax() {
		return 0, nil, errIdentitySerialRange
	}
	var sideBytes []byte
	switch side {
	case "L":
		sideBytes = spec.left
	case "R":
		sideBytes = spec.right
	default:
		return 0, nil, errIdentitySide
	}
	record := bytes.Clone(spec.template)
	putIdentityUint(record[spec.serialOffset:spec.serialOffset+spec.serialLength], serial, spec.serialLittle)
	copy(record[spec.sideOffset:], sideBytes)
	c := spec.checksum
	putIdentityUint(record[c.offset:c.offset+c.length], uint64(c.crc.compute(record[c.coverOffset:c.coverOffset+c.coverLength])), c.little)
	return spec.address, record, nil
}

func (spec *identitySpec) parseRecord(record []byte) (identityReadback, error) {
	if len(record) != len(spec.template) {
		return identityReadback{}, errIdentityLength
	}
	var got identityReadback
	got.serial = identityUint(record[spec.serialOffset:spec.serialOffset+spec.serialLength], spec.serialLittle)
	got.serialOK = got.serial <= spec.serialMax()
	switch sideBytes := record[spec.sideOffset : spec.sideOffset+len(spec.left)]; {
	case bytes.Equal(sideBytes, spec.left):
		got.side = "L"
	case bytes.Equal(sideBytes, spec.right):
		got.side = "R"
	}
	c := spec.checksum
	stored := identityUint(record[c.offset:c.offset+c.length], c.little)
	got.checksumOK = stored == uint64(c.crc.compute(record[c.coverOffset:c.coverOffset+c.coverLength]))
	got.templateOK = true
	for i := range record {
		inField := identityFieldsOverlap(i, 1, spec.serialOffset, spec.serialLength) ||
			identityFieldsOverlap(i, 1, spec.sideOffset, len(spec.left)) ||
			identityFieldsOverlap(i, 1, c.offset, c.length)
		if !inField && record[i] != spec.template[i] {
			got.templateOK = false
			break
		}
	}
	return got, nil
}

func putIdentityUint(dst []byte, value uint64, little bool) {
	for i := range dst {
		b := byte(value >> (8 * i))
		if little {
			dst[i] = b
		} else {
			dst[len(dst)-1-i] = b
		}
	}
}

func identityUint(src []byte, little bool) uint64 {
	var value uint64
	for i := range src {
		b := src[i]
		if little {
			b = src[len(src)-1-i]
		}
		value = value<<8 | uint64(b)
	}
	return value
}

// compute is the bitwise form of the Rocksoft CRC parameter model, so any
// width from 1 to 32 works without a table.
func (p crcParams) compute(data []byte) uint32 {
	top := uint32(1) << (p.width - 1)
	mask := uint32(1<<p.width - 1)
	reg := p.init
	for _, b := range data {
		if p.refin {
			b = bits.Reverse8(b)
		}
		for i := 7; i >= 0; i-- {
			feedback := (reg&top != 0) != (b>>i&1 != 0)
			reg = reg << 1 & mask
			if feedback {
				reg ^= p.poly
			}
		}
	}
	if p.refout {
		reg = bits.Reverse32(reg) >> (32 - p.width)
	}
	return (reg ^ p.xorout) & mask
}
