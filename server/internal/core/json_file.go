package core

import (
	"calin/internal/proto"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
)

// WriteJSON replaces a whole configuration file. Callers serialize writes to the same path.
func WriteJSON(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0777); err != nil {
		return Storage(err)
	}
	data, err := json.Marshal(value, json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		return EncodingFailure(err)
	}
	temp := path + ".tmp"
	f, err := os.Create(temp)
	if err == nil {
		_, err = f.Write(append(data, '\n'))
		if err == nil {
			err = f.Sync()
		}
		if closed := f.Close(); err == nil {
			err = closed
		}
	}
	if err == nil {
		err = os.Rename(temp, path)
	}
	if err != nil {
		_ = os.Remove(temp)
	}
	return Storage(err)
}
func CheckObject(data []byte, required []string, defaults ...string) error {
	if _, err := proto.Canonical(data); err != nil {
		return err
	}
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for _, key := range required {
		if fields[key] == nil {
			return fmt.Errorf("missing field `%s`", key)
		}
	}
	for _, key := range append(required, defaults...) {
		if fields[key].Kind() == 'n' {
			return fmt.Errorf("unexpected null in `%s`", key)
		}
	}
	return nil
}
