//go:build windows

package runtime

import (
	"fmt"
	"golang.org/x/sys/windows"
	"os"
)

func linkLike(path string, info os.FileInfo) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return true
	}
	a, err := windows.GetFileAttributes(p)
	return err != nil || a&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.Mode()&os.ModeSymlink != 0
}
func handleIdentity(f *os.File) (device, id string, links uint64, err error) {
	var i windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &i)
	return fmt.Sprint(i.VolumeSerialNumber), fmt.Sprintf("%d:%d", i.FileIndexHigh, i.FileIndexLow), uint64(i.NumberOfLinks), err
}
