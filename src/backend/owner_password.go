package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/term"

	"microchat/internal/config"
	"microchat/internal/ownerauth"
	"microchat/internal/store"
)

func runAuthCommand(paths config.Paths, args []string) int {
	addingUser := args[0] == "add-user"
	prompt := "新 root 口令："
	if addingUser {
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "用法：microchat -debug add-user <username>（从终端或标准输入读取口令）")
			return 2
		}
		prompt = "新用户口令："
	} else if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "用法：microchat -debug set-owner-password（从终端或标准输入读取口令）")
		return 2
	}
	password, err := readAuthPassword(prompt)
	if err != nil {
		return fail("invalid", err.Error())
	}
	hash, err := ownerauth.HashPassword(password)
	if err != nil {
		return fail("invalid", err.Error())
	}
	if err := os.MkdirAll(paths.DataDir, 0o755); err != nil {
		return report(err)
	}
	st, err := store.Open(filepath.Join(paths.DataDir, "microchat.db"))
	if err != nil {
		return report(err)
	}
	defer st.Close()
	if addingUser {
		username := args[1]
		id, err := st.CreateUser(context.Background(), username, hash)
		switch {
		case errors.Is(err, store.ErrInvalidUsername):
			return fail("invalid", err.Error())
		case errors.Is(err, store.ErrUsernameTaken), errors.Is(err, store.ErrRootPasswordRequired):
			return fail("conflict", err.Error())
		case err != nil:
			return report(err)
		}
		emit(map[string]string{"user_id": id, "username": username})
		return 0
	}
	if err := st.SetOwnerPassword(context.Background(), hash); err != nil {
		return report(err)
	}
	emit(map[string]bool{"password_configured": true})
	return 0
}

func readAuthPassword(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		input, err := io.ReadAll(io.LimitReader(os.Stdin, ownerauth.MaxPasswordBytes+3))
		if err != nil {
			return "", fmt.Errorf("读取标准输入失败: %w", err)
		}
		password := string(input)
		if strings.HasSuffix(password, "\n") {
			password = strings.TrimSuffix(strings.TrimSuffix(password, "\n"), "\r")
		}
		return password, nil
	}

	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", fmt.Errorf("无法打开隐藏输入: %w", err)
	}
	defer term.Restore(fd, state)
	terminal := term.NewTerminal(struct {
		io.Reader
		io.Writer
	}{os.Stdin, os.Stderr}, "")
	password, err := terminal.ReadPassword(prompt)
	if err != nil {
		return "", fmt.Errorf("读取口令失败: %w", err)
	}
	confirm, err := terminal.ReadPassword("再次输入口令：")
	if err != nil {
		return "", fmt.Errorf("读取确认口令失败: %w", err)
	}
	if password != confirm {
		return "", fmt.Errorf("两次输入的口令不同")
	}
	return password, nil
}
