package service

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type countingZeroReader struct {
	remaining int64
	readBytes *atomic.Int64
}

func (r *countingZeroReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	n := min(int64(len(p)), r.remaining)
	clear(p[:n])
	r.remaining -= n
	r.readBytes.Add(n)
	return int(n), nil
}

func (r *countingZeroReader) Close() error {
	return nil
}

func TestDecodeUrlImageDataWithContextBoundedReadAndContextPropagation(t *testing.T) {
	fetchSetting := system_setting.GetFetchSetting()
	origFetch := *fetchSetting
	origClient := httpClient
	origWorkerURL := system_setting.WorkerUrl
	t.Cleanup(func() {
		*fetchSetting = origFetch
		httpClient = origClient
		system_setting.WorkerUrl = origWorkerURL
	})

	// Disable SSRF and worker mode so requests route through the stubbed httpClient.
	fetchSetting.EnableSSRFProtection = false
	system_setting.WorkerUrl = ""

	t.Run("bounds response body reads to probe limit without OOM", func(t *testing.T) {
		var totalRead atomic.Int64
		httpClient = &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				_, hasDeadline := req.Context().Deadline()
				assert.True(t, hasDeadline, "outbound image request must carry a timeout deadline")
				return &http.Response{
					StatusCode: http.StatusOK,
					Status:     "200 OK",
					Header:     http.Header{"Content-Type": []string{"image/png"}},
					Body: &countingZeroReader{
						remaining: 4 * 1024 * 1024, // 4 MiB invalid payload
						readBytes: &totalRead,
					},
				}, nil
			}),
		}

		_, _, err := DecodeUrlImageDataWithContext(context.Background(), "https://example.com/huge-invalid.png")
		require.Error(t, err)
		assert.Equal(t, maxImageConfigProbeBytes, totalRead.Load())
	})

	t.Run("decodes valid png config", func(t *testing.T) {
		var buf bytes.Buffer
		require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 3, 2))))
		pngBytes := buf.Bytes()

		httpClient = &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Status:     "200 OK",
					Header:     http.Header{"Content-Type": []string{"image/png"}},
					Body:       io.NopCloser(bytes.NewReader(pngBytes)),
				}, nil
			}),
		}

		cfg, format, err := DecodeUrlImageDataWithContext(context.Background(), "https://example.com/ok.png")
		require.NoError(t, err)
		assert.Equal(t, "png", format)
		assert.Equal(t, 3, cfg.Width)
		assert.Equal(t, 2, cfg.Height)
	})

	t.Run("propagates cancelled caller context", func(t *testing.T) {
		httpClient = &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return nil, req.Context().Err()
			}),
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, _, err := DecodeUrlImageDataWithContext(ctx, "https://example.com/cancelled.png")
		require.ErrorIs(t, err, context.Canceled)
	})
}

func TestDecodeUrlImageDataWithContextEnforcesSSRFProtection(t *testing.T) {
	configureSSRFTestFetchSetting(t)
	origWorkerURL := system_setting.WorkerUrl
	system_setting.WorkerUrl = ""
	t.Cleanup(func() {
		system_setting.WorkerUrl = origWorkerURL
	})

	_, _, err := DecodeUrlImageDataWithContext(context.Background(), "http://127.0.0.1/internal.png")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "request reject")
}
