// Package fsutil holds small file system helpers shared by several modules.
package fsutil

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
)

func RandHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails since Go 1.24
	return hex.EncodeToString(b)
}

// WriteAtomic replaces path so that readers see either the old or the new content.
func WriteAtomic(path string, data []byte, mode os.FileMode) (err error) {
	tmp := filepath.Join(filepath.Dir(path), ".tmp-"+RandHex(8))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func WriteJSON(path string, v any, mode os.FileMode) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return WriteAtomic(path, append(b, '\n'), mode)
}

type Space struct {
	Total int64 `json:"total"`
	Free  int64 `json:"free"` // available to unprivileged users, never negative
}

func DiskSpace(path string) (Space, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return Space{}, err
	}
	// Field types differ between systems; FreeBSD reports a negative Bavail
	// when only the root reserve is left.
	free := int64(st.Bavail) * int64(st.Bsize) //nolint:unconvert
	return Space{Total: int64(st.Blocks) * int64(st.Bsize), Free: max(free, 0)}, nil
}
