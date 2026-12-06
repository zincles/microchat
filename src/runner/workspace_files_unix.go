//go:build unix && !linux

package main

import (
	"os"
	"syscall"
)

func openWorkspaceAnchor(path string) (*os.File, error) {
	return os.OpenFile(path, syscall.O_DIRECTORY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}

func openRegularWorkspaceFile(root *os.Root, path string, expected os.FileInfo) (*os.File, error) {
	return openCheckedWorkspaceFile(root, path, expected, syscall.O_NONBLOCK|syscall.O_NOFOLLOW)
}
