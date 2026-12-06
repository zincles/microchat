package main

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// O_PATH 只打开路径句柄，不触发设备、FIFO 等特殊文件的打开行为。
const linuxOpenPath = 0x200000

func openWorkspaceAnchor(path string) (*os.File, error) {
	flags := linuxOpenPath | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	fd, err := syscall.Open("/", flags, 0)
	if err != nil {
		return nil, err
	}
	// 逐级固定绝对路径，目录在核对后被符号链接替换也不会改成读取其它位置。
	if path != "/" {
		for part := range strings.SplitSeq(strings.TrimPrefix(path, "/"), "/") {
			next, err := syscall.Openat(fd, part, flags, 0)
			_ = syscall.Close(fd)
			if err != nil {
				return nil, err
			}
			fd = next
		}
	}
	return os.NewFile(uintptr(fd), path), nil
}

func openRegularWorkspaceFile(root *os.Root, path string, expected os.FileInfo) (*os.File, error) {
	probe, err := root.OpenFile(path, linuxOpenPath|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, errWorkspaceEntry
	}
	defer probe.Close()
	info, err := probe.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(expected, info) {
		return nil, errWorkspaceEntry
	}
	// 通过安全核对后的句柄重开，不再次解析工作区中的用户路径。
	return os.Open("/proc/self/fd/" + strconv.FormatUint(uint64(probe.Fd()), 10))
}
