package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"
)

func main() {
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "用法: agent-runner <MicroChat 的 HTTP 或 HTTPS 地址>")
		fmt.Fprintln(flag.CommandLine.Output(), "      agent-runner omp-check")
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if flag.Arg(0) == "omp-check" {
		if err := checkOMP(ctx, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	serverURL, err := parseServerURL(flag.Arg(0))
	if err != nil {
		log.Fatal(err)
	}
	host, err := os.Hostname()
	if err != nil {
		log.Fatalf("读取设备名称: %v", err)
	}
	device := deviceInfo{ID: uuid.NewString(), Name: strings.TrimSpace(host), OS: runtime.GOOS, Arch: runtime.GOARCH}
	if !validDeviceName(device.Name) {
		log.Fatal("设备名称不符合 Runner 上报要求")
	}
	options := &websocket.DialOptions{
		HTTPClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		HTTPHeader: make(http.Header),
	}
	if cookie := os.Getenv("MICROCHAT_RUNNER_COOKIE"); cookie != "" {
		options.HTTPHeader.Set("Cookie", cookie)
	}
	for {
		err := connect(ctx, serverURL.JoinPath(connectPath).String(), options, device)
		if ctx.Err() != nil {
			return
		}
		log.Printf("WebSocket 连接中断: %v，尝试 HTTP 心跳", err)
		err = runHTTP(ctx, serverURL, options.HTTPClient, options.HTTPHeader, device)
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

func connect(ctx context.Context, endpoint string, options *websocket.DialOptions, device deviceInfo) error {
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
	return maintain(ctx, conn)
}
