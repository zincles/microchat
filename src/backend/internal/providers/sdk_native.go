package providers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

func (protocol Protocol) native() bool {
	return protocol == ProtocolAnthropic || protocol == ProtocolGemini
}

// MessageInputKey 是请求体中的对话数组字段，预演和工具回填使用同一字段。
func (protocol Protocol) MessageInputKey() string {
	switch protocol {
	case ProtocolGemini:
		return "contents"
	case ProtocolOpenAIResponse:
		return "input"
	default:
		return "messages"
	}
}

func nativeEndpointHash(p Provider) string {
	base := p.BaseURL
	if p.EffectiveProtocol() == ProtocolAnthropic {
		base = anthropicSDKBase(base)
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(string(p.Vendor)+"\n"+string(p.EffectiveProtocol())+"\n"+strings.TrimRight(base, "/"))))
}

type nativeTransport func(*http.Request) (*http.Response, error)

func (transport nativeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

// SDK 序列化后的覆盖、认证和预演共用同一处。客户端仍沿用渠道的连接与总超时。
func nativeHTTPClient(p Provider, r Request, client *http.Client, observe func(*http.Request) error) *http.Client {
	if client == nil {
		client = NewClient(p).http
	}
	next := client.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	headers := headersFor(p, r)
	sessionHeader := sessionHeaderFor(p)
	protocol := p.EffectiveProtocol()
	adapted := *client
	adapted.Transport = nativeTransport(func(req *http.Request) (*http.Response, error) {
		req = req.Clone(req.Context())
		for _, key := range []string{"Authorization", "X-Api-Key", "X-Goog-Api-Key"} {
			req.Header.Del(key)
		}
		if p.APIKey != "" {
			key := "X-Api-Key"
			if protocol == ProtocolGemini {
				key = "X-Goog-Api-Key"
			}
			req.Header.Set(key, p.APIKey)
		}
		for key, value := range headers {
			if value == "" && strings.EqualFold(key, sessionHeader) {
				continue
			}
			req.Header.Set(key, value)
		}
		if req.Method == http.MethodPost && len(r.Override) > 0 {
			if err := mergeNativeOverride(req, protocol, r.Override); err != nil {
				return nil, err
			}
		}
		if observe != nil {
			if err := observe(req); err != nil {
				if req.Body != nil {
					_ = req.Body.Close()
				}
				return nil, err
			}
		}
		response, err := next.RoundTrip(req)
		if err != nil {
			return nil, err
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			defer response.Body.Close()
			body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
			return nil, &UpstreamError{Status: response.StatusCode, Body: snippet(string(body))}
		}
		if !r.Stream {
			response.Body = http.MaxBytesReader(nil, response.Body, 4<<20)
		}
		return response, nil
	})
	return &adapted
}

func mergeNativeOverride(req *http.Request, protocol Protocol, overrides map[string]json.RawMessage) error {
	var body map[string]json.RawMessage
	err := json.NewDecoder(req.Body).Decode(&body)
	_ = req.Body.Close()
	if err != nil {
		return err
	}
	for key, value := range overrides {
		// Gemini 通过 URL 选择模型与流式方法。两项覆盖已在选路时应用。
		if protocol == ProtocolGemini && (key == "model" || key == "stream") {
			continue
		}
		body[key] = value
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	setNativeBody(req, encoded)
	return nil
}

func setNativeBody(req *http.Request, body []byte) {
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	req.ContentLength = int64(len(body))
}

// NativeModel 是原生发现返回的统一字段。0 表示上游未提供对应的长度。
type NativeModel struct {
	ID, Name                 string
	ContextLength, MaxOutput int64
}

// DiscoverNativeModels 走与生成相同的原生 SDK 和认证配置。
func DiscoverNativeModels(ctx context.Context, p Provider) ([]NativeModel, error) {
	p = ApplyPreset(p.Normalize())
	if err := p.CheckEnabled(); err != nil {
		return nil, err
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	client := nativeHTTPClient(p, Request{}, nil, nil)
	switch p.EffectiveProtocol() {
	case ProtocolAnthropic:
		return listAnthropicModels(ctx, client, p)
	case ProtocolGemini:
		return listGeminiModels(ctx, client, p)
	default:
		return nil, fmt.Errorf("providers: %q 不属于原生发现协议", p.EffectiveProtocol())
	}
}
