package common

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetAudioDurationCaseInsensitiveExt(t *testing.T) {
	wav := MinimalWAV(8000, 8000) // 1 second

	for _, ext := range []string{".wav", ".WAV", ".Wav"} {
		d, err := GetAudioDuration(context.Background(), bytes.NewReader(wav), ext)
		if err != nil {
			t.Fatalf("ext %q: unexpected error: %v", ext, err)
		}
		if d < 0.99 || d > 1.01 {
			t.Fatalf("ext %q: expected ~1s duration, got %v", ext, d)
		}
	}
}

func TestGetAudioDurationUppercaseNotUnsupported(t *testing.T) {
	_, err := GetAudioDuration(context.Background(), bytes.NewReader([]byte("not audio")), ".MP3")
	if err != nil && strings.Contains(err.Error(), "unsupported audio format") {
		t.Fatalf("uppercase extension rejected as unsupported: %v", err)
	}
}

// An mp3 that ends inside a frame is measured by its complete frames; one with no complete frame is still rejected.
func TestGetAudioDurationMP3TruncatedTail(t *testing.T) {
	const bitRate, sampleRate, samplesPerFrame = 128000, 44100, 1152
	mpeg1Layer3Header := []byte{0xFF, 0xFB, 0x90, 0x00}
	frame := make([]byte, samplesPerFrame/8*bitRate/sampleRate)
	copy(frame, mpeg1Layer3Header)
	partial := len(frame) / 4

	d, err := GetAudioDuration(context.Background(), bytes.NewReader(bytes.Repeat(frame, 11)[:10*len(frame)+partial]), ".mp3")
	require.NoError(t, err)
	assert.InDelta(t, 10.0*samplesPerFrame/sampleRate, d, 0.001)

	_, err = GetAudioDuration(context.Background(), bytes.NewReader(frame[:partial]), ".mp3")
	require.Error(t, err)
}
