//go:build !linux

package main

import (
	"errors"
	"os"
)

func lockWorkspaceFile(string) (*os.File, error) {
	return nil, errors.New("工作区配置仅支持 Linux")
}
