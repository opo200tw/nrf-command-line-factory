package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	configDirEnv    = "NRF_FACTORY_CONFIG_DIR"
	configFileName  = "config.json"
	configFileLimit = 64 << 10
)

var errConfigInvalid = errors.New("invalid station config")

type pinnedNRFUtil struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

const nrfutilConfigKey = "nrfutil"

// fields keeps every top-level entry as read, so a rewrite of the nrfutil
// entry does not drop settings written by a newer version.
type stationConfig struct {
	NRFUtil *pinnedNRFUtil
	fields  map[string]json.RawMessage
}

func stationConfigDir() (string, error) {
	if dir := os.Getenv(configDirEnv); dir != "" {
		return dir, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "nrf-factory"), nil
}

func stationConfigPath() (string, error) {
	dir, err := stationConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, configFileName), nil
}

func loadStationConfig(path string) (stationConfig, error) {
	var config stationConfig
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return config, nil
	}
	if err != nil {
		return config, fmt.Errorf("%w: %v", errConfigInvalid, err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, configFileLimit+1))
	if err != nil {
		return config, fmt.Errorf("%w: %v", errConfigInvalid, err)
	}
	if len(data) > configFileLimit {
		return config, fmt.Errorf("%w: larger than %d bytes", errConfigInvalid, configFileLimit)
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return config, fmt.Errorf("%w: not a JSON object", errConfigInvalid)
	}
	if err := json.Unmarshal(trimmed, &config.fields); err != nil {
		return stationConfig{}, fmt.Errorf("%w: %v", errConfigInvalid, err)
	}
	if raw, ok := config.fields[nrfutilConfigKey]; ok {
		if err := json.Unmarshal(raw, &config.NRFUtil); err != nil {
			return stationConfig{}, fmt.Errorf("%w: %v", errConfigInvalid, err)
		}
	}
	if pin := config.NRFUtil; pin != nil {
		if !filepath.IsAbs(pin.Path) {
			return stationConfig{}, fmt.Errorf("%w: nrfutil.path is not absolute", errConfigInvalid)
		}
		sum, ok := parseSHA256(pin.SHA256)
		if !ok {
			return stationConfig{}, fmt.Errorf("%w: nrfutil.sha256 is not 64 hex digits", errConfigInvalid)
		}
		pin.SHA256 = sum
	}
	return config, nil
}

func parseSHA256(s string) (string, bool) {
	if len(s) != 2*sha256.Size {
		return "", false
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", false
	}
	return strings.ToLower(s), true
}

// saveStationConfig replaces the file through a rename so a crash never leaves
// a half-written config behind.
func saveStationConfig(path string, config stationConfig) error {
	fields := make(map[string]json.RawMessage, len(config.fields)+1)
	for key, value := range config.fields {
		fields[key] = value
	}
	delete(fields, nrfutilConfigKey)
	if config.NRFUtil != nil {
		pin, err := json.Marshal(config.NRFUtil)
		if err != nil {
			return err
		}
		fields[nrfutilConfigKey] = pin
	}
	data, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	temp, err := os.CreateTemp(dir, configFileName+".*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tempPath)
		}
	}()
	if runtime.GOOS != "windows" {
		if err := temp.Chmod(0o600); err != nil {
			temp.Close()
			return err
		}
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		return err
	}
	committed = true
	return nil
}

func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

var errPinnedMismatch = errors.New("pinned nrfutil does not match its recorded SHA-256")

// verifyPinnedNRFUtil returns an error wrapping fs.ErrNotExist only when the
// pinned file is gone; every other failure means the file cannot be trusted.
func verifyPinnedNRFUtil(pin pinnedNRFUtil) error {
	info, err := os.Stat(pin.Path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errPinnedMismatch
	}
	sum, err := hashFile(pin.Path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return fmt.Errorf("%w: %v", errPinnedMismatch, err)
	}
	if sum != pin.SHA256 {
		return errPinnedMismatch
	}
	return nil
}

type pinResult struct {
	path    string
	sha256  string
	version string
}

func pinNRFUtil(arg, configPath string, magics [][]byte, probe func(string) toolStatus) (pinResult, error) {
	if strings.TrimSpace(arg) == "" {
		return pinResult{}, errors.New("請提供 nrfutil 的路徑")
	}
	path, err := filepath.EvalSymlinks(arg)
	if err != nil {
		return pinResult{}, fmt.Errorf("找不到檔案：%v", err)
	}
	if !filepath.IsAbs(path) {
		return pinResult{}, fmt.Errorf("請提供絕對路徑：%s", arg)
	}
	info, err := os.Stat(path)
	if err != nil {
		return pinResult{}, fmt.Errorf("找不到檔案：%v", err)
	}
	if !info.Mode().IsRegular() {
		return pinResult{}, fmt.Errorf("不是一般檔案：%s", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return pinResult{}, fmt.Errorf("無法讀取檔案：%v", err)
	}
	head := make([]byte, 4)
	n, err := io.ReadFull(file, head)
	file.Close()
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return pinResult{}, fmt.Errorf("無法讀取檔案：%v", err)
	}
	if !hasToolMagic(head[:n], magics) {
		return pinResult{}, fmt.Errorf("不是 nrfutil 執行檔：%s", path)
	}
	sum, err := hashFile(path)
	if err != nil {
		return pinResult{}, fmt.Errorf("無法計算 SHA-256：%v", err)
	}
	status := probe(path)
	if status.coreVersion == "" || !strings.Contains(strings.ToLower(status.coreVersion), "nrfutil") {
		return pinResult{}, fmt.Errorf("無法確認是 nrfutil（執行 --version 失敗或輸出不符）：%s", path)
	}
	if after, err := hashFile(path); err != nil || after != sum {
		return pinResult{}, fmt.Errorf("檔案在檢查期間被更動：%s", path)
	}
	config, err := loadStationConfig(configPath)
	if err != nil {
		config = stationConfig{}
	}
	config.NRFUtil = &pinnedNRFUtil{Path: path, SHA256: sum}
	if err := saveStationConfig(configPath, config); err != nil {
		return pinResult{}, fmt.Errorf("無法寫入設定檔 %s：%v", configPath, err)
	}
	return pinResult{path: path, sha256: sum, version: status.coreVersion}, nil
}

func earlyExitConflict(given map[string]bool) error {
	var modes []string
	for _, name := range []string{"version", "check", "set-nrfutil", "unset-nrfutil"} {
		if given[name] {
			modes = append(modes, "-"+name)
		}
	}
	if (given["set-nrfutil"] || given["unset-nrfutil"]) && len(modes) > 1 {
		return fmt.Errorf("用法錯誤：%s 不能同時使用", strings.Join(modes, "、"))
	}
	return nil
}

func runPinCommand(set bool, path string, stdout, stderr io.Writer) int {
	configPath, err := stationConfigPath()
	if err != nil {
		fmt.Fprintf(stderr, "找不到設定目錄：%v\n", err)
		return 1
	}
	if set {
		result, err := pinNRFUtil(path, configPath, toolMagics(runtime.GOOS), probeNRFUtil)
		if err != nil {
			fmt.Fprintln(stderr, "未設定 nrfutil："+err.Error())
			return 1
		}
		fmt.Fprintf(stdout, "已設定 nrfutil：%s\n", result.path)
		fmt.Fprintf(stdout, "SHA-256：%s\n", result.sha256)
		fmt.Fprintf(stdout, "版本：%s\n", result.version)
		return 0
	}
	removed, err := unpinNRFUtil(configPath)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if removed {
		fmt.Fprintln(stdout, "已清除設定的 nrfutil")
	} else {
		fmt.Fprintln(stdout, "沒有設定 nrfutil，不需清除")
	}
	return 0
}

// A config that cannot be parsed is replaced, because clearing the pin is one
// of the documented repairs for it.
func unpinNRFUtil(configPath string) (bool, error) {
	config, err := loadStationConfig(configPath)
	if err == nil && config.NRFUtil == nil {
		return false, nil
	}
	if err != nil {
		config = stationConfig{}
	}
	config.NRFUtil = nil
	if err := saveStationConfig(configPath, config); err != nil {
		return false, fmt.Errorf("無法寫入設定檔 %s：%v", configPath, err)
	}
	return true, nil
}
