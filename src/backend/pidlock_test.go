package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

func TestAcquireInstanceLockRelease(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, instanceLockName)
	release, err := acquireInstanceLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)

	first, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if competingRelease, err := acquireInstanceLock(dir); !errors.Is(err, syscall.EWOULDBLOCK) {
		if competingRelease != nil {
			competingRelease()
		}
		t.Fatalf("锁已持有时应拒绝第二次获取：%v", err)
	}
	release()

	second, err := os.Stat(path)
	if err != nil || !os.SameFile(first, second) {
		t.Fatalf("释放后应保留原锁文件：%v", err)
	}
	release, err = acquireInstanceLock(dir)
	if err != nil {
		t.Fatalf("释放后应能重新获取锁：%v", err)
	}
	t.Cleanup(release)
}

func TestAcquireInstanceLockProcess(t *testing.T) {
	const childDataDir = "MICROCHAT_TEST_INSTANCE_LOCK_DIR"
	if dir := os.Getenv(childDataDir); dir != "" {
		release, err := acquireInstanceLock(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		fmt.Println("已持锁")
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}

	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAcquireInstanceLockProcess$")
	child.Env = append(os.Environ(), childDataDir+"="+dir)
	child.Stderr = os.Stderr
	stdin, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if child.ProcessState == nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	})
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "已持锁\n" {
		t.Fatalf("子进程未取得锁：%q，%v", line, err)
	}

	// 另一个目录遗留的 PID 恰好对应活进程时，旧文件不应影响获取锁。
	legacyDir := t.TempDir()
	legacyPath := filepath.Join(legacyDir, "microchat.pid")
	legacyPID := strconv.Itoa(child.Process.Pid)
	if err := os.WriteFile(legacyPath, []byte(legacyPID), 0o600); err != nil {
		t.Fatal(err)
	}
	release, err := acquireInstanceLock(legacyDir)
	if err != nil {
		t.Fatalf("旧 PID 文件应被忽略：%v", err)
	}
	release()
	if data, err := os.ReadFile(legacyPath); err != nil || string(data) != legacyPID {
		t.Fatalf("旧 PID 文件被修改：%q，%v", data, err)
	}
	if competingRelease, err := acquireInstanceLock(dir); !errors.Is(err, syscall.EWOULDBLOCK) {
		if competingRelease != nil {
			competingRelease()
		}
		t.Fatalf("活的子进程应继续独占服务锁：%v", err)
	}

	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	release, err = acquireInstanceLock(dir)
	if err != nil {
		t.Fatalf("持锁进程异常退出后应能重新取得锁：%v", err)
	}
	t.Cleanup(release)
}
