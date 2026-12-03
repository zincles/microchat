// Package runner 定义上报设备信息的连接协议。
package runner

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/google/uuid"
)

const (
	ConnectPath      = "/api/v1/runners/connect"
	HandshakeTimeout = 5 * time.Second
	MessageLimit     = 1024
)

type Device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	OS   string `json:"os"`
	Arch string `json:"arch"`
}

func (d Device) Valid() bool {
	id, err := uuid.Parse(d.ID)
	return err == nil && id.Version() == 4 && id.String() == d.ID &&
		validLabel(d.Name, 255) && validLabel(d.OS, 32) && validLabel(d.Arch, 32)
}

func validLabel(value string, limit int) bool {
	return value != "" && len(value) <= limit && utf8.ValidString(value) &&
		strings.TrimSpace(value) == value && strings.IndexFunc(value, unicode.IsControl) == -1
}

// Maintain 在空闲时检测半开连接。握手完成后只有 WebSocket 控制帧。
func Maintain(ctx context.Context, conn *websocket.Conn) error {
	ctx = conn.CloseRead(ctx)
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Ping(pingCtx)
			cancel()
			if err != nil {
				return err
			}
		}
	}
}
