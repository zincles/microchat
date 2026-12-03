package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"time"
)

const heartbeatInterval = 15 * time.Second

func runHTTP(ctx context.Context, server *url.URL, client *http.Client, header http.Header, device deviceInfo, registered chan<- struct{}) error {
	payload, err := json.Marshal(device)
	if err != nil {
		return err
	}
	endpoint := server.JoinPath("/api/v1/runners/heartbeat").String()
	if err := requestHTTP(ctx, client, header, http.MethodPost, endpoint, payload); err != nil {
		return err
	}
	log.Printf("已通过 HTTP 心跳连接 MicroChat，设备 %s (%s/%s)", device.Name, device.OS, device.Arch)
	signalRegistration(registered)
	connected := true
	delay := heartbeatInterval
	for {
		select {
		case <-ctx.Done():
			release := server.JoinPath("/api/v1/runners", device.ID).String()
			_ = requestHTTP(context.Background(), client, header, http.MethodDelete, release, nil)
			return ctx.Err()
		case <-time.After(delay):
		}
		if err := requestHTTP(ctx, client, header, http.MethodPost, endpoint, payload); err != nil {
			if ctx.Err() == nil {
				log.Printf("Runner 心跳失败: %v，3 秒后重试", err)
			}
			connected = false
			delay = 3 * time.Second
			continue
		}
		if !connected {
			signalRegistration(registered)
			connected = true
		}
		delay = heartbeatInterval
	}
}

func requestHTTP(ctx context.Context, client *http.Client, header http.Header, method, endpoint string, payload []byte) error {
	requestCtx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, method, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	if header != nil {
		req.Header = header.Clone()
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("服务器返回 HTTP %d", resp.StatusCode)
	}
	return nil
}
