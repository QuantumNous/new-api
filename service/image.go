package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/MoeForge/moego/base64"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"golang.org/x/image/webp"
)

const (
	imageDownloadTimeout         = 30 * time.Second
	defaultMaxImageDownloadBytes = int64(30 * 1024 * 1024)
	maxImageConfigProbeBytes     = int64(64 * 1024)
)

func maxImageDownloadBytes() int64 {
	if constant.MaxFileDownloadMB > 0 {
		return int64(constant.MaxFileDownloadMB) * 1024 * 1024
	}
	return defaultMaxImageDownloadBytes
}

// doImageDownloadRequest fetches an external image URL with context propagation,
// a bounded request timeout, and SSRF protection reuse.
func doImageDownloadRequest(ctx context.Context, originUrl string) (*http.Response, context.CancelFunc, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, imageDownloadTimeout)

	if system_setting.EnableWorker() {
		if !system_setting.WorkerAllowHttpImageRequestEnabled && !strings.HasPrefix(originUrl, "https") {
			cancel()
			return nil, nil, fmt.Errorf("only support https url")
		}
		fetchSetting := system_setting.GetFetchSetting()
		if err := common.ValidateURLWithFetchSetting(originUrl, fetchSetting.EnableSSRFProtection, fetchSetting.AllowPrivateIp, fetchSetting.DomainFilterMode, fetchSetting.IpFilterMode, fetchSetting.DomainList, fetchSetting.IpList, fetchSetting.AllowedPorts, fetchSetting.ApplyIPFilterForDomain); err != nil {
			cancel()
			return nil, nil, fmt.Errorf("request reject: %v", err)
		}
		workerUrl := system_setting.WorkerUrl
		if !strings.HasSuffix(workerUrl, "/") {
			workerUrl += "/"
		}
		workerPayload, err := common.Marshal(&WorkerRequest{
			URL: originUrl,
			Key: system_setting.WorkerValidKey,
		})
		if err != nil {
			cancel()
			return nil, nil, fmt.Errorf("failed to marshal worker payload: %v", err)
		}
		httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, workerUrl, bytes.NewBuffer(workerPayload))
		if err != nil {
			cancel()
			return nil, nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		client := GetHttpClient()
		if client == nil {
			client = &http.Client{Timeout: imageDownloadTimeout}
		}
		resp, err := client.Do(httpReq)
		if err != nil {
			cancel()
			return nil, nil, err
		}
		return resp, cancel, nil
	}

	if err := ValidateSSRFProtectedFetchURL(originUrl); err != nil {
		cancel()
		return nil, nil, fmt.Errorf("request reject: %v", err)
	}
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, originUrl, nil)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	client := GetSSRFProtectedHTTPClient()
	if client == nil {
		client = newProtectedFetchHTTPClient()
	}
	common.SysLog(common.LogText("downloading from origin: %s, reason: %s", common.MaskSensitiveInfo(originUrl), "image"))
	resp, err := client.Do(httpReq)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	return resp, cancel, nil
}

// return image.Config, format, clean base64 string, error
func DecodeBase64ImageData(base64String string) (image.Config, string, string, error) {
	// 去除base64数据的URL前缀（如果有）
	if idx := strings.Index(base64String, ","); idx != -1 {
		base64String = base64String[idx+1:]
	}

	if len(base64String) == 0 {
		return image.Config{}, "", "", errors.New("base64 string is empty")
	}

	// 将base64字符串解码为字节切片
	decodedData, err := base64.StdEncoding.DecodeString(base64String)
	if err != nil {
		fmt.Println(common.LogText("Error: Failed to decode base64 string"))
		return image.Config{}, "", "", fmt.Errorf("failed to decode base64 string: %s", err.Error())
	}

	// 创建一个bytes.Buffer用于存储解码后的数据
	reader := bytes.NewReader(decodedData)
	config, format, err := getImageConfig(reader)
	return config, format, base64String, err
}

func DecodeBase64FileData(base64String string) (string, string, error) {
	var mimeType string
	var idx int
	idx = strings.Index(base64String, ",")
	if idx == -1 {
		_, file_type, base64, err := DecodeBase64ImageData(base64String)
		return "image/" + file_type, base64, err
	}
	mimeType = base64String[:idx]
	base64String = base64String[idx+1:]
	idx = strings.Index(mimeType, ";")
	if idx == -1 {
		_, file_type, base64, err := DecodeBase64ImageData(base64String)
		return "image/" + file_type, base64, err
	}
	mimeType = mimeType[:idx]
	idx = strings.Index(mimeType, ":")
	if idx == -1 {
		_, file_type, base64, err := DecodeBase64ImageData(base64String)
		return "image/" + file_type, base64, err
	}
	mimeType = mimeType[idx+1:]
	return mimeType, base64String, nil
}

// GetImageFromUrl 获取图片的类型和base64编码的数据
func GetImageFromUrl(url string) (mimeType string, data string, err error) {
	return GetImageFromUrlWithContext(context.Background(), url)
}

// GetImageFromUrlWithContext downloads an image with context propagation, timeout, and SSRF protection.
func GetImageFromUrlWithContext(ctx context.Context, url string) (mimeType string, data string, err error) {
	resp, cancel, err := doImageDownloadRequest(ctx, url)
	if err != nil {
		return "", "", fmt.Errorf("failed to download image: %w", err)
	}
	defer cancel()
	defer resp.Body.Close()

	// Check HTTP status code
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("failed to download image: HTTP %d", resp.StatusCode)
	}

	contentType := resp.Header.Get("Content-Type")
	if contentType != "application/octet-stream" && !strings.HasPrefix(contentType, "image/") {
		return "", "", fmt.Errorf("invalid content type: %s, required image/*", contentType)
	}
	maxImageSize := maxImageDownloadBytes()

	// Check Content-Length if available
	if resp.ContentLength > maxImageSize {
		return "", "", fmt.Errorf("image size %d exceeds maximum allowed size of %d bytes", resp.ContentLength, maxImageSize)
	}

	// Use LimitReader to prevent reading oversized images
	limitReader := io.LimitReader(resp.Body, maxImageSize+1)
	buffer := &bytes.Buffer{}

	written, err := io.Copy(buffer, limitReader)
	if err != nil {
		return "", "", fmt.Errorf("failed to read image data: %w", err)
	}
	if written > maxImageSize {
		return "", "", fmt.Errorf("image size exceeds maximum allowed size of %d bytes", maxImageSize)
	}

	data = base64.StdEncoding.EncodeToString(buffer.Bytes())
	mimeType = contentType

	// Handle application/octet-stream type
	if mimeType == "application/octet-stream" {
		_, format, _, err := DecodeBase64ImageData(data)
		if err != nil {
			return "", "", err
		}
		mimeType = "image/" + format
	}

	return mimeType, data, nil
}

func DecodeUrlImageData(imageUrl string) (image.Config, string, error) {
	return DecodeUrlImageDataWithContext(context.Background(), imageUrl)
}

// DecodeUrlImageDataWithContext probes remote image dimensions using bounded reads,
// context propagation, request timeout, and SSRF protection.
func DecodeUrlImageDataWithContext(ctx context.Context, imageUrl string) (image.Config, string, error) {
	response, cancel, err := doImageDownloadRequest(ctx, imageUrl)
	if err != nil {
		common.SysLog(common.LogText("fail to get image from url: %s", err.Error()))
		return image.Config{}, "", err
	}
	defer cancel()
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		err = fmt.Errorf("fail to get image from url: %s", response.Status)
		return image.Config{}, "", err
	}

	mimeType := response.Header.Get("Content-Type")

	if mimeType != "application/octet-stream" && !strings.HasPrefix(mimeType, "image/") {
		return image.Config{}, "", fmt.Errorf("invalid content type: %s, required image/*", mimeType)
	}

	var readData []byte
	for _, limit := range []int64{1024 * 8, 1024 * 24, maxImageConfigProbeBytes} {
		common.SysLog(common.LogText("try to decode image config with limit: %d", limit))

		need := limit - int64(len(readData))
		if need > 0 {
			chunk, readErr := io.ReadAll(io.LimitReader(response.Body, need))
			readData = append(readData, chunk...)
			if readErr != nil {
				return image.Config{}, "", fmt.Errorf("failed to read image data: %w", readErr)
			}
		}

		var config image.Config
		var format string
		config, format, err = getImageConfig(io.LimitReader(bytes.NewReader(readData), limit))
		if err == nil {
			return config, format, nil
		}
		if int64(len(readData)) < limit {
			break
		}
	}

	return image.Config{}, "", err // 返回最后一个错误
}

func getImageConfig(reader io.Reader) (image.Config, string, error) {
	// Read bounded data so we can retry with different decoders without OOM risk
	data, readErr := io.ReadAll(io.LimitReader(reader, maxImageDownloadBytes()))
	if readErr != nil {
		return image.Config{}, "", fmt.Errorf("failed to read image data: %w", readErr)
	}

	// 读取图片的头部信息来获取图片尺寸
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err == nil {
		return config, format, nil
	}
	common.SysLog(common.LogText("fail to decode image config(gif, jpg, png): %s", err.Error()))

	config, err = webp.DecodeConfig(bytes.NewReader(data))
	if err == nil {
		return config, "webp", nil
	}
	common.SysLog(common.LogText("fail to decode image config(webp): %s", err.Error()))

	// Try HEIF/HEIC: parse ISOBMFF ispe box for dimensions
	if heifMime := detectHEIF(data); heifMime != "" {
		formatName := "heif"
		if heifMime == "image/heic" {
			formatName = "heic"
		}
		if w, h, ok := parseHEIFDimensions(data); ok {
			return image.Config{Width: w, Height: h}, formatName, nil
		}
		return image.Config{}, "", fmt.Errorf("failed to decode HEIF/HEIC image dimensions")
	}

	return image.Config{}, "", err
}
