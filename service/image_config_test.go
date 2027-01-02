package service

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"

	"github.com/MoeForge/moego/base64"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mixedChromaJPEG encodes a 4:2:0 JPEG and rewrites the Cr sampling factor to
// 2x2, giving the Y=2x2, Cb=1x1, Cr=2x2 layout that Cloudflare Images emits.
func mixedChromaJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	src := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			src.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, src, &jpeg.Options{Quality: 80}))
	data := buf.Bytes()

	// SOF0: FF C0 len(2) precision(1) height(2) width(2) count(1), then
	// id(1) sampling(1) table(1) per component.
	sof := bytes.Index(data, []byte{0xFF, 0xC0})
	require.GreaterOrEqual(t, sof, 0)
	require.Equal(t, byte(3), data[sof+9])
	require.Equal(t, []byte{0x22, 0x11, 0x11}, []byte{data[sof+11], data[sof+14], data[sof+17]})
	data[sof+17] = 0x22

	_, _, err := image.DecodeConfig(bytes.NewReader(data))
	require.ErrorContains(t, err, "luma/chroma subsampling ratio", "fixture must hit the image/jpeg limitation")
	return data
}

func TestImageConfigReadsJPEGSizeFromFrameHeader(t *testing.T) {
	decoders := map[string]func([]byte) (image.Config, string, error){
		"decodeImageConfig": decodeImageConfig,
		"DecodeBase64ImageData": func(data []byte) (image.Config, string, error) {
			config, format, _, err := DecodeBase64ImageData(base64.StdEncoding.EncodeToString(data))
			return config, format, err
		},
	}
	mixed := mixedChromaJPEG(t, 470, 1024)
	malformed := map[string][]byte{
		"no frame header":                  {0xFF, 0xD8, 0xFF, 0xD9},
		"frame header cut inside the size": {0xFF, 0xD8, 0xFF, 0xC0, 0x00, 0x11, 0x08, 0x04},
		"frame header cut after the size":  {0xFF, 0xD8, 0xFF, 0xC0, 0x00, 0x11, 0x08, 0x04, 0x00, 0x01, 0xD6, 0x03},
		"frame header without components":  {0xFF, 0xD8, 0xFF, 0xC0, 0x00, 0x07, 0x08, 0x00, 0x01, 0x00, 0x02},
	}

	for name, decode := range decoders {
		t.Run(name+"/mixed chroma sampling", func(t *testing.T) {
			config, format, err := decode(mixed)
			require.NoError(t, err)
			assert.Equal(t, "jpeg", format)
			assert.Equal(t, 470, config.Width)
			assert.Equal(t, 1024, config.Height)
		})

		for input, data := range malformed {
			t.Run(name+"/"+input+" reports invalid JPEG input", func(t *testing.T) {
				_, _, err := decode(data)
				require.ErrorContains(t, err, "failed to decode JPEG image config")
				assert.True(t, IsMediaInputError(err), "a broken JPEG is invalid client input, not a server error")
			})
		}
	}
}
