package providers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"microchat/internal/model"
)

func TestSupportsImageFamily(t *testing.T) {
	for _, tt := range []struct {
		vendor   Vendor
		protocol Protocol
		gpt      bool
		grok     bool
	}{
		{VendorOpenAI, "", true, false},
		{VendorXAI, "", false, true},
		{VendorCustom, ProtocolOpenAIResponse, true, true},
		{" OpenAI ", ProtocolChatCompletion, true, false},
		{" xAI ", ProtocolChatCompletion, false, true},
		{VendorCustom, ProtocolSystemOne, false, false},
		{VendorOpenAI, " SYSTEMONE ", false, false},
		{VendorXAI, ProtocolSystemOne, false, false},
		{VendorOpenRouter, ProtocolOpenAIResponse, false, false},
		{VendorDummy, ProtocolChatCompletion, false, false},
		{"", "", false, false},
	} {
		p := Provider{Vendor: tt.vendor, Protocol: tt.protocol}
		for family, want := range map[string]bool{
			model.ImageFamilyGPT:  tt.gpt,
			model.ImageFamilyGrok: tt.grok,
			"":                    false,
			"unknown":             false,
		} {
			if got := p.SupportsImageFamily(family); got != want {
				t.Errorf("SupportsImageFamily(%q, %q, %q) = %v, want %v", tt.vendor, tt.protocol, family, got, want)
			}
		}
	}
}

func TestGenerateImageUsesChannel(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "preset-key")
	t.Setenv("XAI_API_KEY", "xai-preset-key")
	t.Setenv("OPENAI_ORG_ID", "unrelated-org")
	t.Setenv("OPENAI_PROJECT_ID", "unrelated-project")
	data := testGeneratedPNG(t)
	const prompt = "画一只在云上睡觉的猫"
	const sessionHeader = "X-Image-Job"
	header := sessionHeader
	gptOptions := model.ImageOptions{Family: model.ImageFamilyGPT, Size: "1536x1024", Quality: "high"}
	gptFields := map[string]any{"size": "1536x1024", "quality": "high"}
	for _, tt := range []struct {
		vendor        Vendor
		model         string
		apiKey        string
		authorization string
		options       model.ImageOptions
		fields        map[string]any
	}{
		{" OPENAI ", "gpt-image-2.6-sunburst", "configured-key", "Bearer configured-key", gptOptions, gptFields},
		{VendorOpenAI, "gpt-image-2.5-flare-2026-09-08", "", "Bearer preset-key", gptOptions, gptFields},
		{VendorCustom, "gateway/image-alias", "", "", gptOptions, gptFields},
		{
			VendorXAI, "grok-imagine-image", "", "Bearer xai-preset-key",
			model.ImageOptions{Family: model.ImageFamilyGrok, Quality: "auto", AspectRatio: "auto", Resolution: "1k"},
			map[string]any{"response_format": "b64_json", "aspect_ratio": "auto", "resolution": "1k"},
		},
		{
			VendorCustom, "gateway/grok-alias", "custom-key", "Bearer custom-key",
			model.ImageOptions{Family: model.ImageFamilyGrok, Quality: "medium", AspectRatio: "16:9", Resolution: "2k"},
			map[string]any{"response_format": "b64_json", "aspect_ratio": "16:9", "resolution": "2k", "quality": "medium"},
		},
	} {
		t.Run(tt.model, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/gateway/v1/images/generations" {
					t.Errorf("request = %s %s", r.Method, r.URL.Path)
				}
				for key, want := range map[string]string{
					"Authorization":       tt.authorization,
					"OpenAI-Organization": "",
					"OpenAI-Project":      "",
					"Accept":              "application/json",
					"User-Agent":          "channel-client",
					"X-Channel":           "channel-header",
					sessionHeader:         "job-id",
				} {
					if got := r.Header.Get(key); got != want {
						t.Errorf("header %s = %q, want %q", key, got, want)
					}
				}
				var request map[string]any
				want := map[string]any{"model": tt.model, "prompt": prompt, "n": float64(1)}
				for key, value := range tt.fields {
					want[key] = value
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || !reflect.DeepEqual(request, want) {
					t.Errorf("request = %v, want %v; error = %v", request, want, err)
				}
				// 有些兼容网关用 text/plain 返回 JSON。
				_, _ = io.WriteString(w, imageResponse(base64.StdEncoding.EncodeToString(data)))
			}))
			defer server.Close()
			p := Provider{
				Vendor: tt.vendor, Protocol: ProtocolOpenAIResponse, BaseURL: server.URL + "/gateway/v1/",
				APIKey: tt.apiKey, SessionHeader: &header, ClientUAOverride: "channel-client",
				Headers:   map[string]string{"X-Channel": "channel-header"},
				Endpoints: map[Protocol]string{ProtocolOpenAIResponse: server.URL + "/other/v1/responses"},
			}
			got, contentType, err := NewClient(p).GenerateImage(context.Background(), p, "job-id", tt.model, prompt, tt.options)
			if err != nil || contentType != "image/png" || !bytes.Equal(got, data) {
				t.Fatalf("image = %d bytes, type = %q, error = %v", len(got), contentType, err)
			}
		})
	}
}

func TestGenerateImageDoesNotRetryOrExposeUpstreamBody(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Location", "/another-endpoint")
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(status)
				_, _ = fmt.Fprintf(w, `{"error":{"message":%q}}`, r.Header.Get("Authorization")+" "+r.Header.Get("X-Secret"))
			}))
			defer server.Close()
			p := Provider{Vendor: VendorCustom, BaseURL: server.URL, APIKey: "secret-key", Headers: map[string]string{"X-Secret": "secret-header"}}
			options := model.ImageOptions{Family: model.ImageFamilyGPT, Size: "auto", Quality: "auto"}
			_, _, err := NewClient(p).GenerateImage(context.Background(), p, "job-id", "model", "prompt", options)
			var upstream *UpstreamError
			if !errors.As(err, &upstream) || upstream.Status != status || upstream.Body != http.StatusText(status) {
				t.Fatalf("error = %v, want sanitized status %d", err, status)
			}
			if calls.Load() != 1 {
				t.Fatalf("upstream requests = %d, want 1", calls.Load())
			}
		})
	}
}

func TestDecodeGeneratedImage(t *testing.T) {
	pngData := testGeneratedPNG(t)
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, image.NewRGBA(image.Rect(0, 0, 1, 1)), nil); err != nil {
		t.Fatal(err)
	}
	const webpLossless = "UklGRh4AAABXRUJQVlA4TBEAAAAvAAAAAAfQ//73v/+BiOh/AAA="
	const webpLossy = "UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoBAAEAAUAmJaQAA3AA/vz0AAA="
	for _, tt := range []struct {
		name    string
		encoded string
		mime    string
	}{
		{"PNG", base64.StdEncoding.EncodeToString(pngData), "image/png"},
		{"JPEG", base64.StdEncoding.EncodeToString(jpegData.Bytes()), "image/jpeg"},
		{"WebP lossless", webpLossless, "image/webp"},
		{"WebP lossy", webpLossy, "image/webp"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data, contentType, err := decodeGeneratedImage(io.NopCloser(strings.NewReader(imageResponse(tt.encoded))))
			if err != nil || contentType != tt.mime || base64.StdEncoding.EncodeToString(data) != tt.encoded {
				t.Fatalf("image = %d bytes, type = %q, error = %v", len(data), contentType, err)
			}
		})
	}

	for _, tt := range []struct{ name, body string }{
		{"invalid base64", imageResponse("!@#")},
		{"unsupported bytes", imageResponse(base64.StdEncoding.EncodeToString([]byte("<html>not an image</html>")))},
		{"truncated PNG", imageResponse(base64.StdEncoding.EncodeToString(pngData[:len(pngData)-1]))},
		{"truncated JPEG", imageResponse(base64.StdEncoding.EncodeToString(jpegData.Bytes()[:jpegData.Len()-1]))},
		{"truncated WebP", imageResponse("UklGRiQAAABXRUJQVlA4IBgA")},
		{"URL only", `{"data":[{"url":"http://127.0.0.1:1/"}]}`},
		{"multiple images", fmt.Sprintf(`{"data":[{"b64_json":%q},{"b64_json":%q}]}`, webpLossless, webpLossy)},
		{"malformed JSON", `{"data":[`},
		{"trailing JSON", imageResponse(webpLossless) + `{}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data, contentType, err := decodeGeneratedImage(io.NopCloser(strings.NewReader(tt.body)))
			if err == nil || data != nil || contentType != "" {
				t.Fatalf("image = %d bytes, type = %q, error = %v", len(data), contentType, err)
			}
		})
	}
}

func testGeneratedPNG(t *testing.T) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func imageResponse(encoded string) string {
	return fmt.Sprintf(`{"created":1,"data":[{"b64_json":%q}]}`, encoded)
}
