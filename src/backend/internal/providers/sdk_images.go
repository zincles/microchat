package providers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"

	"microchat/internal/model"
)

const (
	maxGeneratedImageBytes  = 32 << 20
	maxGeneratedImagePixels = 16 << 20
)

func normalizedImageVendor(p Provider) Vendor {
	return Vendor(strings.ToLower(strings.TrimSpace(string(p.EffectiveVendor()))))
}

// SupportsImageFamily 判断渠道能否使用指定模型系列的生图端点。
func (p Provider) SupportsImageFamily(family string) bool {
	protocol := strings.TrimSpace(string(p.EffectiveProtocol()))
	if strings.EqualFold(protocol, string(ProtocolSystemOne)) || p.EffectiveProtocol().native() {
		return false
	}
	vendor := normalizedImageVendor(p)
	switch family {
	case model.ImageFamilyGPT:
		return vendor == VendorOpenAI || vendor == VendorCustom
	case model.ImageFamilyGrok:
		return vendor == VendorXAI || vendor == VendorCustom
	default:
		return false
	}
}

// GenerateImage 请求一张图，返回通过格式与尺寸检查的原始字节。
func (c *Client) GenerateImage(ctx context.Context, p Provider, jobID, modelID, prompt string, options model.ImageOptions) ([]byte, string, error) {
	if err := p.CheckEnabled(); err != nil {
		return nil, "", err
	}
	if !p.SupportsImageFamily(options.Family) {
		return nil, "", errors.New("providers: 此渠道不支持生图")
	}
	p.Vendor = normalizedImageVendor(p)
	p = ApplyPreset(p)
	if strings.TrimSpace(p.BaseURL) == "" {
		return nil, "", fmt.Errorf("providers: %s 缺少 base_url", p.ID)
	}
	release, err := acquireEndpoint(ctx, p)
	if err != nil {
		return nil, "", err
	}
	defer release()

	client := *c.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	opts := sdkRequestOptions(p.BaseURL, p, Request{SessionID: jobID, Model: modelID}, &client)
	var resp *http.Response
	service := openai.NewImageService(opts...)
	params := openai.ImageGenerateParams{
		Model:  modelID,
		Prompt: prompt,
		N:      openai.Int(1),
	}
	switch options.Family {
	case model.ImageFamilyGPT:
		// GPT Image 始终返回 base64 JSON，response_format 是旧模型的参数。
		params.Size = openai.ImageGenerateParamsSize(options.Size)
		params.Quality = openai.ImageGenerateParamsQuality(options.Quality)
	case model.ImageFamilyGrok:
		params.ResponseFormat = "b64_json"
		params.SetExtraFields(map[string]any{
			"aspect_ratio": options.AspectRatio,
			"resolution":   options.Resolution,
		})
		if options.Quality != "auto" {
			params.Quality = openai.ImageGenerateParamsQuality(options.Quality)
		}
	}
	_, err = service.Generate(ctx, params, option.WithResponseBodyInto(&resp), option.WithMiddleware(sanitizedImageStatus))
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	return decodeGeneratedImage(resp.Body)
}

func sanitizedImageStatus(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	resp, err := next(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, &UpstreamError{Status: resp.StatusCode, Body: http.StatusText(resp.StatusCode)}
	}
	return resp, nil
}

func decodeGeneratedImage(body io.ReadCloser) ([]byte, string, error) {
	encoding := base64.StdEncoding
	maxEncoded := encoding.EncodedLen(maxGeneratedImageBytes)
	// 为 base64 字符串之外的 JSON 字段预留空间。
	decoder := json.NewDecoder(http.MaxBytesReader(nil, body, int64(maxEncoded)+(64<<10)))
	var result struct {
		Data []struct {
			B64JSON string `json:"b64_json"`
		} `json:"data"`
	}
	if err := decoder.Decode(&result); err != nil {
		return nil, "", fmt.Errorf("providers: 无法读取生图响应: %w", err)
	}
	if err := decoder.Decode(new(struct{})); err != io.EOF {
		if err != nil {
			return nil, "", fmt.Errorf("providers: 无法读取生图响应: %w", err)
		}
		return nil, "", errors.New("providers: 生图响应包含多余的 JSON")
	}
	if len(result.Data) != 1 || result.Data[0].B64JSON == "" {
		return nil, "", errors.New("providers: 上游需要返回一张 base64 编码的图片")
	}
	encoded := result.Data[0].B64JSON
	if len(encoded) > maxEncoded {
		return nil, "", errors.New("providers: 上游图片超出大小限制")
	}
	data, err := encoding.Strict().DecodeString(encoded)
	if err != nil {
		return nil, "", fmt.Errorf("providers: 上游图片 base64 无效: %w", err)
	}
	if len(data) > maxGeneratedImageBytes {
		return nil, "", errors.New("providers: 上游图片超出大小限制")
	}

	contentType := http.DetectContentType(data)
	if !validGeneratedImage(data, contentType) {
		return nil, "", errors.New("providers: 上游图片损坏或格式不受支持")
	}
	return data, contentType, nil
}

func validGeneratedImage(data []byte, contentType string) bool {
	switch contentType {
	case "image/png":
		if !bytes.HasSuffix(data, []byte("\x00\x00\x00\x00IEND\xae\x42\x60\x82")) {
			return false
		}
	case "image/jpeg":
		if !bytes.HasSuffix(data, []byte("\xff\xd9")) {
			return false
		}
	case "image/webp":
		return validGeneratedWebP(data)
	default:
		return false
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	return err == nil && validGeneratedImageDimensions(config.Width, config.Height)
}

func validGeneratedImageDimensions(width, height int) bool {
	return width > 0 && height > 0 && height <= maxGeneratedImagePixels/width
}

// 只检查 RIFF 容器与静态图帧头，避免为校验分配像素缓冲区。
func validGeneratedWebP(data []byte) bool {
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" ||
		binary.LittleEndian.Uint32(data[4:8]) != uint32(len(data)-8) {
		return false
	}
	var width, height int
	for chunks := data[12:]; len(chunks) != 0; {
		if len(chunks) < 8 {
			return false
		}
		size := binary.LittleEndian.Uint32(chunks[4:8])
		if uint64(size)+uint64(size%2) > uint64(len(chunks)-8) {
			return false
		}
		chunk := chunks[8 : 8+int(size)]
		switch string(chunks[:4]) {
		case "VP8 ":
			if width != 0 || len(chunk) < 11 || chunk[0]&1 != 0 || string(chunk[3:6]) != "\x9d\x01\x2a" {
				return false
			}
			width = int(binary.LittleEndian.Uint16(chunk[6:8]) & 0x3fff)
			height = int(binary.LittleEndian.Uint16(chunk[8:10]) & 0x3fff)
			partitionSize := int(chunk[0]>>5) | int(chunk[1])<<3 | int(chunk[2])<<11
			if width == 0 || height == 0 || partitionSize == 0 || partitionSize > len(chunk)-10 {
				return false
			}
		case "VP8L":
			if width != 0 || len(chunk) < 6 || chunk[0] != 0x2f || chunk[4]>>5 != 0 {
				return false
			}
			dimensions := binary.LittleEndian.Uint32(chunk[1:5])
			width = int(dimensions&0x3fff) + 1
			height = int(dimensions>>14&0x3fff) + 1
		}
		chunks = chunks[8+int(size)+int(size%2):]
	}
	return validGeneratedImageDimensions(width, height)
}
