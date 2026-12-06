//go:build !unix

package main

import "os"

func openWorkspaceAnchor(path string) (*os.File, error) {
	return os.Open(path)
}

func openRegularWorkspaceFile(root *os.Root, path string, expected os.FileInfo) (*os.File, error) {
	return openCheckedWorkspaceFile(root, path, expected, os.O_RDONLY)
}
