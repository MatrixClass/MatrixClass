package updatepkg

import (
	"errors"
	"golang.org/x/sys/windows"
)

func checkSpace(dir string, size int64) error {
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	var available uint64
	if err := windows.GetDiskFreeSpaceEx(path, &available, nil, nil); err != nil {
		return err
	}
	if available < uint64(size) {
		return errors.New("磁盘空间不足，请更换保存目录")
	}
	return nil
}
