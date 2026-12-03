package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// The release ships the package files that 3rd/MANIFEST.json lists; the flow
// looks them up by name built from the pinned versions, so a version bump that
// misses either side would only surface on a station.
func TestManifestPackagesMatchThePinnedVersions(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "3rd", "MANIFEST.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Files []struct {
			File     string `json:"file"`
			Package  string `json:"package"`
			Version  string `json:"version"`
			Platform string `json:"platform"`
		} `json:"files"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	platforms := map[string][2]string{
		"windows-x86_64": {"windows", "amd64"},
		"darwin-arm64":   {"darwin", "arm64"},
	}
	versions := map[string]string{"nrfutil": testedCoreVersion, "nrfutil-device": testedDeviceVersion}
	thisPlatform := map[string]bool{}
	packages := 0
	for _, f := range manifest.Files {
		if f.Package == "" {
			continue
		}
		packages++
		want, ok := versions[f.Package]
		if !ok {
			t.Errorf("%s: unknown package %q", f.File, f.Package)
			continue
		}
		if f.Version != want {
			t.Errorf("%s: version %q, want the pinned %q", f.File, f.Version, want)
		}
		target, ok := platforms[f.Platform]
		if !ok {
			t.Errorf("%s: platform %q has no Go target here", f.File, f.Platform)
			continue
		}
		if name := f.Package + "-" + nrfutilTargetTriple(target[0], target[1]) + "-" + want + ".tar.gz"; f.File != name {
			t.Errorf("%s: the flow looks for %s", f.File, name)
		}
		if target[0] == runtime.GOOS && target[1] == runtime.GOARCH {
			thisPlatform[f.File] = true
		}
	}
	if packages == 0 {
		t.Fatal("MANIFEST.json lists no package files")
	}
	if len(thisPlatform) == 0 {
		t.Logf("no package files are listed for %s/%s", runtime.GOOS, runtime.GOARCH)
		return
	}
	core, device := nrfutilPackageNames(pinnedNRFUtilVersions())
	if !thisPlatform[core] || !thisPlatform[device] || len(thisPlatform) != 2 {
		t.Errorf("listed for this platform: %v; the flow looks for %s and %s", thisPlatform, core, device)
	}
}
