package thirdparty

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const thirdPartyDir = "../../3rd"

var nonBinaryFiles = map[string]bool{
	"MANIFEST.json": true,
	"NOTICE":        true,
}

var osMetadataFiles = map[string]bool{
	".DS_Store": true,
	"Thumbs.db": true,
}

var packageNames = map[string]bool{
	"nrfutil":        true,
	"nrfutil-device": true,
}

type platformInfo struct {
	triple       string
	zipName      string
	expectedList string
}

var releasePlatforms = map[string]platformInfo{
	"windows-x86_64": {
		triple:       "x86_64-pc-windows-msvc",
		zipName:      "windows-amd64.zip",
		expectedList: "for expected in dist/nrf-factory-windows-amd64.exe ",
	},
	"darwin-arm64": {
		triple:       "aarch64-apple-darwin",
		zipName:      "darwin-arm64.zip",
		expectedList: "for expected in dist/nrf-factory-darwin-arm64 ",
	},
}

type manifest struct {
	Files []struct {
		File     string `json:"file"`
		Platform string `json:"platform"`
		Package  string `json:"package"`
		Version  string `json:"version"`
		SHA256   string `json:"sha256"`
		Size     int64  `json:"size"`
	} `json:"files"`
}

func loadManifest(t *testing.T) manifest {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(thirdPartyDir, "MANIFEST.json"))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	if len(m.Files) == 0 {
		t.Fatal("manifest lists no files")
	}
	return m
}

func fileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func TestManifestMatchesFiles(t *testing.T) {
	m := loadManifest(t)
	seen := map[string]bool{}
	for _, e := range m.Files {
		if e.File == "" || filepath.Base(e.File) != e.File {
			t.Errorf("manifest entry %q must be a bare file name in 3rd/", e.File)
			continue
		}
		if seen[e.File] {
			t.Errorf("manifest lists %s twice", e.File)
		}
		seen[e.File] = true
		got, size, err := fileSHA256(filepath.Join(thirdPartyDir, e.File))
		if err != nil {
			t.Errorf("%s: %v", e.File, err)
			continue
		}
		if got != e.SHA256 {
			t.Errorf("%s: sha256 is %s, manifest says %s", e.File, got, e.SHA256)
		}
		if size != e.Size {
			t.Errorf("%s: size is %d, manifest says %d", e.File, size, e.Size)
		}
	}
}

func TestPackageEntriesIdentifiable(t *testing.T) {
	m := loadManifest(t)
	count := map[string]map[string]int{}
	for _, e := range m.Files {
		if e.Package == "" {
			if strings.HasPrefix(e.File, "nrfutil-") && strings.HasSuffix(e.File, ".tar.gz") {
				t.Errorf("%s looks like a package file but has no package field", e.File)
			}
			continue
		}
		if !packageNames[e.Package] {
			t.Errorf("%s: package %q is not nrfutil or nrfutil-device", e.File, e.Package)
			continue
		}
		info, ok := releasePlatforms[e.Platform]
		if !ok {
			t.Errorf("%s: platform %q is not a release platform", e.File, e.Platform)
			continue
		}
		if want := e.Package + "-" + info.triple + "-" + e.Version + ".tar.gz"; e.File != want {
			t.Errorf("%s: package, platform and version name %s", e.File, want)
		}
		if count[e.Platform] == nil {
			count[e.Platform] = map[string]int{}
		}
		count[e.Platform][e.Package]++
	}
	for platform := range releasePlatforms {
		for pkg := range packageNames {
			if n := count[platform][pkg]; n != 1 {
				t.Errorf("platform %s has %d %s package entries, want 1", platform, n, pkg)
			}
		}
	}
}

func readBlock(t *testing.T, path, start string, inBlock func(string) bool) (string, []string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var block []string
	started := false
	for _, line := range strings.Split(string(data), "\n") {
		if !started {
			started = strings.HasPrefix(strings.TrimSpace(line), start)
			continue
		}
		if !inBlock(line) {
			break
		}
		block = append(block, line)
	}
	if !started {
		t.Fatalf("%s: no line starting with %q", path, start)
	}
	return string(data), block
}

func checkPackaging(t *testing.T, m manifest, path, whole string, block []string, marker func(platformInfo) string) {
	t.Helper()
	lines := map[string]string{}
	for platform, info := range releasePlatforms {
		var found []string
		for _, line := range block {
			if strings.Contains(line, marker(info)) {
				found = append(found, line)
			}
		}
		if len(found) != 1 {
			t.Errorf("%s: %d lines for platform %s containing %q, want 1", path, len(found), platform, marker(info))
			continue
		}
		lines[platform] = found[0]
		for other, otherInfo := range releasePlatforms {
			if other != platform && strings.Contains(found[0], otherInfo.triple) {
				t.Errorf("%s: the %s line names a %s file (%s)", path, platform, other, otherInfo.triple)
			}
		}
	}
	for _, e := range m.Files {
		if e.Package == "" {
			continue
		}
		if n := strings.Count(whole, e.File); n != 1 {
			t.Errorf("%s names %s %d times, want 1", path, e.File, n)
		}
		line, ok := lines[e.Platform]
		if ok && !strings.Contains(line, "3rd/"+e.File) {
			t.Errorf("%s: the %s line does not include 3rd/%s", path, e.Platform, e.File)
		}
	}
}

func TestPackageFilesInMakefile(t *testing.T) {
	m := loadManifest(t)
	whole, block := readBlock(t, "../../Makefile", "package:", func(line string) bool {
		return strings.HasPrefix(line, "\t")
	})
	checkPackaging(t, m, "Makefile", whole, block, func(p platformInfo) string { return p.zipName })
}

func TestPackageFilesInReleaseWorkflow(t *testing.T) {
	m := loadManifest(t)
	whole, block := readBlock(t, "../../.github/workflows/release.yml", "- name: verify package contents", func(line string) bool {
		return !strings.HasPrefix(strings.TrimSpace(line), "- name:")
	})
	checkPackaging(t, m, "release.yml", whole, block, func(p platformInfo) string { return p.expectedList })
}

func unlistedFiles(dir string, listed map[string]bool) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var unlisted []string
	for _, de := range entries {
		name := de.Name()
		if listed[name] || nonBinaryFiles[name] || osMetadataFiles[name] {
			continue
		}
		unlisted = append(unlisted, name)
	}
	return unlisted, nil
}

func TestNoUnlistedFiles(t *testing.T) {
	m := loadManifest(t)
	listed := map[string]bool{}
	for _, e := range m.Files {
		listed[e.File] = true
	}
	unlisted, err := unlistedFiles(thirdPartyDir, listed)
	if err != nil {
		t.Fatalf("read 3rd/: %v", err)
	}
	for _, name := range unlisted {
		t.Errorf("3rd/%s is not listed in 3rd/MANIFEST.json", name)
	}
}

func TestUnlistedFilesSkipsOnlyOSMetadata(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"nrfutil", "NOTICE", "MANIFEST.json", ".DS_Store", "Thumbs.db", "._nrfutil", "desktop.ini", "extra.exe"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := unlistedFiles(dir, map[string]bool{"nrfutil": true})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"._nrfutil", "desktop.ini", "extra.exe"}
	if len(got) != len(want) {
		t.Fatalf("unlisted = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("unlisted = %v, want %v", got, want)
		}
	}
}
