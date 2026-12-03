package thirdparty

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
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

type manifest struct {
	Files []struct {
		File     string `json:"file"`
		Platform string `json:"platform"`
		Package  string `json:"package"`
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
	seen := map[[2]string]string{}
	for _, e := range m.Files {
		if e.Package == "" {
			continue
		}
		if !packageNames[e.Package] {
			t.Errorf("%s: package %q is not nrfutil or nrfutil-device", e.File, e.Package)
		}
		if e.Platform == "" {
			t.Errorf("%s: package entry has no platform", e.File)
		}
		key := [2]string{e.Platform, e.Package}
		if prev, ok := seen[key]; ok {
			t.Errorf("%s and %s are both package %s for platform %s", prev, e.File, e.Package, e.Platform)
		}
		seen[key] = e.File
	}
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
