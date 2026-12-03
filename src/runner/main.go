package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"
)

func main() {
	var ompProjects, codexProjects projectList
	var browseRoots []string
	flag.Func("browse-root", "允许在网页浏览并添加此目录下的 Linux 工作区（可重复）", func(dir string) error {
		browseRoots = append(browseRoots, dir)
		return nil
	})
	stateFile := flag.String("workspace-state", "", "工作区关联文件（缺省按服务器地址区分）")
	flag.Func("omp-project", "仅共享指定 OMP 工作区（可重复）", ompProjects.add)
	flag.Func("codex-project", "仅共享指定 Codex 工作区（可重复）", codexProjects.add)
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "用法: agent-runner [选项] <MicroChat 的 HTTP 或 HTTPS 地址>")
		fmt.Fprintln(flag.CommandLine.Output(), "      agent-runner omp-check")
		fmt.Fprintln(flag.CommandLine.Output(), "不指定工作区时，共享本机 Agent 会话记录里的所有工作区。")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if flag.Arg(0) == "omp-check" {
		if len(ompProjects)+len(codexProjects)+len(browseRoots) != 0 || *stateFile != "" {
			log.Fatal("项目共享选项仅适用于连接 MicroChat")
		}
		if err := checkOMP(ctx, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	serverURL, err := parseServerURL(flag.Arg(0))
	if err != nil {
		log.Fatal(err)
	}
	controlKey := os.Getenv("MICROCHAT_RUNNER_CONTROL_KEY")
	if controlKey != "" && (!validLabel(controlKey, 128) || len(controlKey) < 26 || !validControlOrigin(serverURL)) {
		log.Fatal("远程会话需要 26–128 字节的本机密钥，并使用 HTTPS 或本机回环 IP")
	}
	if controlKey == "" && (len(browseRoots) != 0 || *stateFile != "") {
		log.Fatal("工作区管理必须启用 Runner 控制口令")
	}
	workspaces, err := openRunnerWorkspaces(serverURL.String(), *stateFile, browseRoots, controlKey != "")
	if err != nil {
		log.Fatal(err)
	}
	defer workspaces.close()
	host, err := os.Hostname()
	if err != nil {
		log.Fatalf("读取设备名称: %v", err)
	}
	device := deviceInfo{ID: uuid.NewString(), Name: strings.TrimSpace(host), OS: runtime.GOOS, Arch: runtime.GOARCH}
	if !validLabel(device.Name, 255) {
		log.Fatal("设备名称不符合 Runner 上报要求")
	}
	options := &websocket.DialOptions{
		HTTPClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		HTTPHeader: make(http.Header),
	}
	options.HTTPHeader.Set("X-MicroChat-Runner-Key", rand.Text())
	if cookie := os.Getenv("MICROCHAT_RUNNER_COOKIE"); cookie != "" {
		options.HTTPHeader.Set("Cookie", cookie)
	}
	registered := make(chan struct{}, 1)
	refreshCatalog := make(chan catalogRefresh)
	var local atomic.Pointer[localCatalog]
	catalogHeader := options.HTTPHeader
	if controlKey != "" {
		sum := sha256.Sum256([]byte(controlKey))
		catalogHeader = options.HTTPHeader.Clone()
		catalogHeader.Set("X-MicroChat-Runner-Control-Hash", hex.EncodeToString(sum[:]))
		remoteDone := make(chan struct{})
		go func() {
			defer close(remoteDone)
			endpoint := serverURL.JoinPath("/api/v1/runners", device.ID, "conversation")
			runRemote(ctx, options.HTTPClient, options.HTTPHeader, endpoint, &local, workspaces, refreshCatalog)
		}()
		defer func() {
			stop()
			<-remoteDone
		}()
	}
	catalogDone := make(chan struct{})
	go func() {
		defer close(catalogDone)
		endpoint := serverURL.JoinPath("/api/v1/runners", device.ID, "catalog").String()
		runCatalog(ctx, options.HTTPClient, catalogHeader, endpoint, ompProjects, codexProjects, registered, &local, workspaces, refreshCatalog)
	}()
	defer func() {
		stop()
		<-catalogDone
	}()
	for {
		err := connect(ctx, serverURL.JoinPath(connectPath).String(), options, device, registered)
		if ctx.Err() != nil {
			return
		}
		log.Printf("WebSocket 连接中断: %v，尝试 HTTP 心跳", err)
		err = runHTTP(ctx, serverURL, options.HTTPClient, options.HTTPHeader, device, registered)
		if ctx.Err() != nil {
			return
		}
		log.Printf("Runner 连接已中断: %v，3 秒后重连", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func parseServerURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, fmt.Errorf("请提供 MicroChat 的 HTTP 或 HTTPS 部署地址")
	}
	return u, nil
}

func connect(ctx context.Context, endpoint string, options *websocket.DialOptions, device deviceInfo, registered chan<- struct{}) error {
	handshake, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	conn, response, err := websocket.Dial(handshake, endpoint, options)
	if err != nil {
		if response != nil {
			return fmt.Errorf("服务器返回 HTTP %d", response.StatusCode)
		}
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(messageLimit)
	if err := wsjson.Write(handshake, conn, device); err != nil {
		return err
	}
	var registeredID string
	if err := wsjson.Read(handshake, conn, &registeredID); err != nil {
		return err
	}
	if registeredID != device.ID {
		return fmt.Errorf("服务器未确认设备登记")
	}
	cancel()
	log.Printf("已连接 MicroChat，设备 %s (%s/%s)", device.Name, device.OS, device.Arch)
	signalRegistration(registered)
	return maintain(ctx, conn)
}
