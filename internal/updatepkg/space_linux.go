package updatepkg

import (
	"errors"
	"golang.org/x/sys/unix"
)

func checkSpace(dir string, size int64) error {
	var info unix.Statfs_t
	if err := unix.Statfs(dir, &info); err != nil {
		return err
	}
	if uint64(info.Bavail)*uint64(info.Bsize) < uint64(size) {
		return errors.New("磁盘空间不足，请更换保存目录")
	}
	return nil
}
