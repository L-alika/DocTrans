package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

type Settings struct {
	Mode string
	Dark bool
}

func (v Settings) valid() bool { return v.Mode == "quick" || v.Mode == "hd" || v.Mode == "archive" }
func Load(dir string) (Settings, error) {
	b, err := os.ReadFile(filepath.Join(dir, "preferences.json"))
	if os.IsNotExist(err) {
		return Settings{Mode: "quick"}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	var v Settings
	if json.Unmarshal(b, &v) != nil || !v.valid() {
		return Settings{}, errors.New("偏好文件无法读取，请备份后检查 preferences.json")
	}
	return v, nil
}
func Save(dir string, v Settings) error {
	if !v.valid() {
		return errors.New("未知处理模式")
	}
	f, err := os.CreateTemp(dir, "settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(v)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, "preferences.json"))
}
