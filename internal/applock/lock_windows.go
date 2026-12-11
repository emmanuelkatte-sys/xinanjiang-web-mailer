//go:build windows

package applock

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// Lock 是持有中的文件锁。
type Lock struct {
	f  *os.File
	ol windows.Overlapped
}

// Acquire 以非阻塞方式获取独占锁；已被占用时返回错误。
func Acquire(path string) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	h := windows.Handle(f.Fd())
	l := &Lock{f: f}
	err = windows.LockFileEx(h,
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, &l.ol)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("数据目录已被另一个实例占用（%s）", path)
	}
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(fmt.Sprintf("%d\n", os.Getpid())), 0)
	return l, nil
}

// Release 释放锁（幂等）。
func (l *Lock) Release() {
	if l == nil || l.f == nil {
		return
	}
	_ = windows.UnlockFileEx(windows.Handle(l.f.Fd()), 0, 1, 0, &l.ol)
	_ = l.f.Close()
	l.f = nil
}
