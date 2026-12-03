package main

import (
	"errors"
	"os"
	"syscall"
)

func lockWorkspaceFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, errors.New("另一 Runner 正在使用同一工作区配置；请停止旧进程或指定独立的 -workspace-state")
	}
	return f, nil
}
