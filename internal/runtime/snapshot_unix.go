//go:build !windows

package runtime

import (
	"fmt"
	"os"
	"syscall"
)

func linkLike(_ string, info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }
func handleIdentity(f *os.File) (device, id string, links uint64, err error) {
	i, err := f.Stat()
	if err != nil {
		return "", "", 0, err
	}
	s := i.Sys().(*syscall.Stat_t)
	return fmt.Sprint(s.Dev), fmt.Sprint(s.Ino), uint64(s.Nlink), nil
}
