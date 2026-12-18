package netutil

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"approute/internal/model"
)

func LoadState(path string) (model.State, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return model.State{}, nil
	}
	if err != nil {
		return model.State{}, err
	}
	var st model.State
	if err := json.Unmarshal(b, &st); err != nil {
		return model.State{}, err
	}
	return st, nil
}

func SaveState(path string, st model.State) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func RemoveState(path string) {
	_ = os.Remove(path)
}

func PIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func RemoveFileIfExists(path string) {
	if path == "" {
		return
	}
	_ = os.Remove(path)
}
