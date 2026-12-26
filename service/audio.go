package service

import (
	stdbase64 "encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/MoeForge/moego/base64"
	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/tokenkit"
)

const (
	// defaultAudioFallbackTokens matches the historical FileTypeAudio fallback
	// when audio bytes are unavailable (file_id, remote URL) or unparseable.
	defaultAudioFallbackTokens = 256
	// openAIAudioTokensPerSecond matches OpenAI gpt-6.3-astra billed audio
	// input tokenization (20 billed input tokens/s, up to 20 min / 50 MiB).
	openAIAudioTokensPerSecond = 20.0
	// geminiAudioTokensPerSecond matches Gemini's published audio tokenization.
	geminiAudioTokensPerSecond = 32.0
	// openAIMaxAudioDurationSeconds caps per-clip OpenAI audio estimates at
	// gpt-6.3-astra's documented 20-minute ceiling (24,000 tokens).
	openAIMaxAudioDurationSeconds = 20 * 60
	// audioHeaderWindowBytes bounds base64 decoding per clip to ~64 KiB
	// (a multiple of 3 so the head slice stays aligned to 4-char base64 blocks).
	audioHeaderWindowBytes = 65535
	// audioFallbackBytesPerSecond approximates typical compressed audio
	// (~128 kbps) when valid inline audio bytes are not raw PCM or WAV.
	audioFallbackBytesPerSecond = 16000.0
	minAudioSampleRate          = 1000
	maxAudioSampleRate          = 384000
	defaultPCMSampleRate        = 24000
	defaultG711SampleRate       = 8000
)

func parseAudio(audioBase64 string, format string) (duration float64, err error) {
	audioData, err := base64.StdEncoding.DecodeString(audioBase64)
	if err != nil {
		return 0, fmt.Errorf("base64 decode error: %v", err)
	}

	var samplesCount int
	var sampleRate int

	switch format {
	case "pcm16":
		samplesCount = len(audioData) / 2 // 16位 = 2字节每样本
		sampleRate = 24000                // 24kHz
	case "g711_ulaw", "g711_alaw":
		samplesCount = len(audioData) // 8位 = 1字节每样本
		sampleRate = 8000             // 8kHz
	default:
		samplesCount = len(audioData) // 8位 = 1字节每样本
		sampleRate = 8000             // 8kHz
	}

	duration = float64(samplesCount) / float64(sampleRate)
	return duration, nil
}

func DecodeBase64AudioData(audioBase64 string) (string, error) {
	// 检查并移除 data:audio/xxx;base64, 前缀
	idx := strings.Index(audioBase64, ",")
	if idx != -1 {
		audioBase64 = audioBase64[idx+1:]
	}

	// 校验 Base64 数据
	_, err := base64.StdEncoding.ValidateString(audioBase64)
	if err != nil {
		return "", fmt.Errorf("base64 decode error: %v", err)
	}

	return audioBase64, nil
}

// estimateAudioInputTokens estimates input tokens for one inline or referenced
// audio input without making network requests or decoding full payloads into RAM.
func estimateAudioInputTokens(file *types.FileMeta, model string) int {
	if file == nil || file.Source == nil || file.Source.IsURL() {
		return defaultAudioFallbackTokens
	}

	tokensPerSec := openAIAudioTokensPerSecond
	maxDurationSec := float64(relaycommon.MaxTaskDurationSeconds)
	switch tokenkit.ModelFamily(model) {
	case tokenkit.FamilyGemini:
		tokensPerSec = geminiAudioTokensPerSecond
	case tokenkit.FamilyOpenAI:
		tokensPerSec = openAIAudioTokensPerSecond
		maxDurationSec = float64(openAIMaxAudioDurationSeconds)
	}

	raw := file.Source.GetRawData()
	sourceMime := ""
	if b64Source, ok := file.Source.(*types.Base64Source); ok {
		sourceMime = b64Source.MimeType
	}

	payload, dataMime, dataSampleRate, ok := parseAudioDataURL(raw)
	if !ok || payload == "" {
		return defaultAudioFallbackTokens
	}

	head, decodedBytes, ok := decodeAudioBase64Head(payload)
	if !ok || len(head) == 0 || decodedBytes <= 0 {
		return defaultAudioFallbackTokens
	}

	formatHint := normalizeAudioFormat(file.AudioFormat)
	if formatHint == "" {
		formatHint = normalizeAudioFormat(dataMime)
	}
	if formatHint == "" {
		formatHint = normalizeAudioFormat(sourceMime)
	}
	sampleRate := file.AudioSampleRate
	if sampleRate < minAudioSampleRate || sampleRate > maxAudioSampleRate {
		sampleRate = dataSampleRate
	}

	if duration, ok := parseRawPCMDuration(formatHint, sampleRate, decodedBytes); ok {
		if tokens, valid := audioDurationToTokens(duration, maxDurationSec, tokensPerSec); valid {
			return tokens
		}
	}

	if duration, ok := parseWAVDuration(head, decodedBytes); ok {
		if tokens, valid := audioDurationToTokens(duration, maxDurationSec, tokensPerSec); valid {
			return tokens
		}
	}

	// Compressed containers and other valid inline audio payloads fall back to a
	// conservative 128 kbps byte-rate estimate with a non-zero floor.
	sizeDuration := float64(decodedBytes) / audioFallbackBytesPerSecond
	if tokens, valid := audioDurationToTokens(sizeDuration, maxDurationSec, tokensPerSec); valid {
		return max(defaultAudioFallbackTokens, tokens)
	}
	return defaultAudioFallbackTokens
}

func audioDurationToTokens(durationSec, maxDurationSec, tokensPerSec float64) (int, bool) {
	if math.IsNaN(durationSec) || math.IsInf(durationSec, 0) || durationSec <= 0 {
		return 0, false
	}
	if durationSec > maxDurationSec {
		durationSec = maxDurationSec
	}
	tokens := common.QuotaRound(math.Ceil(durationSec * tokensPerSec))
	return max(tokens, 1), true
}

func normalizeAudioFormat(format string) string {
	format = strings.TrimSpace(strings.ToLower(format))
	if before, _, ok := strings.Cut(format, ";"); ok {
		format = strings.TrimSpace(before)
	}
	return format
}

func parseAudioDataURL(raw string) (payload string, mimeType string, sampleRate int, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", 0, false
	}
	if len(raw) < 5 || !strings.EqualFold(raw[:5], "data:") {
		return raw, "", 0, true
	}

	// Bound the header scan so a malformed data URL without a comma cannot scan megabytes.
	headerLimit := min(len(raw), 512)
	commaIdx := strings.IndexByte(raw[:headerLimit], ',')
	if commaIdx < 0 {
		return "", "", 0, false
	}

	header := raw[5:commaIdx]
	isBase64 := false
	first := true
	for part := range strings.SplitSeq(header, ";") {
		part = strings.TrimSpace(part)
		if first {
			mimeType = strings.ToLower(part)
			first = false
			continue
		}
		if strings.EqualFold(part, "base64") {
			isBase64 = true
			continue
		}
		if key, val, hasEq := strings.Cut(part, "="); hasEq {
			key = strings.TrimSpace(key)
			if strings.EqualFold(key, "sample_rate") || strings.EqualFold(key, "rate") {
				if parsed, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && parsed >= minAudioSampleRate && parsed <= maxAudioSampleRate {
					sampleRate = parsed
				}
			}
		}
	}
	if !isBase64 {
		return "", "", 0, false
	}

	return strings.TrimSpace(raw[commaIdx+1:]), mimeType, sampleRate, true
}

func decodeAudioBase64Head(payload string) (head []byte, decodedBytes int64, ok bool) {
	prefixLen := min(len(payload), 256)
	if !strings.ContainsAny(payload[:prefixLen], " \t\r\n") {
		n := len(payload)
		if n%4 == 1 {
			return nil, 0, false
		}
		pad := 0
		if n >= 1 && payload[n-1] == '=' {
			pad++
		}
		if n >= 2 && payload[n-2] == '=' {
			pad++
		}
		if n%4 == 0 {
			decodedBytes = int64(n/4)*3 - int64(pad)
		} else {
			if pad > 0 {
				return nil, 0, false
			}
			decodedBytes = int64(n/4)*3 + int64(n%4-1)
		}
		if decodedBytes <= 0 {
			return nil, 0, false
		}

		maxChars := (audioHeaderWindowBytes / 3) * 4
		chunk := payload[:min(n, maxChars)]
		if len(chunk) < n {
			chunk = chunk[:len(chunk)-len(chunk)%4]
		}
		encoding := stdbase64.StdEncoding
		if len(chunk)%4 != 0 {
			encoding = stdbase64.RawStdEncoding
		}
		decoded, err := encoding.DecodeString(chunk)
		if err != nil || len(decoded) == 0 {
			return nil, 0, false
		}
		return decoded, decodedBytes, true
	}

	head, err := io.ReadAll(io.LimitReader(
		stdbase64.NewDecoder(stdbase64.StdEncoding, strings.NewReader(payload)),
		audioHeaderWindowBytes,
	))
	if err != nil || len(head) == 0 {
		return nil, 0, false
	}
	if len(head) < audioHeaderWindowBytes {
		return head, int64(len(head)), true
	}

	sampleLen := min(len(payload), 4096)
	nonWS := 0
	for i := range sampleLen {
		switch payload[i] {
		case ' ', '\t', '\r', '\n':
		default:
			nonWS++
		}
	}
	if nonWS == 0 {
		return nil, 0, false
	}
	estimated := int64(float64(len(payload)) * float64(nonWS) / float64(sampleLen) * 3.0 / 4.0)
	return head, max(estimated, int64(len(head))), true
}

func parseRawPCMDuration(format string, sampleRate int, decodedBytes int64) (float64, bool) {
	if decodedBytes <= 0 {
		return 0, false
	}
	var bytesPerSample int
	var defaultRate int
	switch format {
	case "audio/pcm", "pcm", "pcm16", "pcm_s16le", "audio/l16":
		bytesPerSample = 2
		defaultRate = defaultPCMSampleRate
	case "audio/pcmu", "g711_ulaw", "ulaw", "mulaw", "audio/pcma", "g711_alaw", "alaw":
		bytesPerSample = 1
		defaultRate = defaultG711SampleRate
	default:
		return 0, false
	}
	if sampleRate < minAudioSampleRate || sampleRate > maxAudioSampleRate {
		sampleRate = defaultRate
	}
	return float64(decodedBytes) / float64(sampleRate*bytesPerSample), true
}

func parseWAVDuration(head []byte, totalBytes int64) (float64, bool) {
	if len(head) < 12 || string(head[0:4]) != "RIFF" || string(head[8:12]) != "WAVE" {
		return 0, false
	}
	var audioFormat uint16
	var byteRate uint32
	var sampleRate uint32
	var numChannels uint16
	var bitsPerSample uint16
	var dataSize int64 = -1
	var dataOffset int64

	for offset := 12; offset+8 <= len(head); {
		chunkID := string(head[offset : offset+4])
		chunkSize := int64(binary.LittleEndian.Uint32(head[offset+4 : offset+8]))
		payloadStart := offset + 8
		switch chunkID {
		case "fmt ":
			if payloadStart+16 <= len(head) {
				audioFormat = binary.LittleEndian.Uint16(head[payloadStart : payloadStart+2])
				numChannels = binary.LittleEndian.Uint16(head[payloadStart+2 : payloadStart+4])
				sampleRate = binary.LittleEndian.Uint32(head[payloadStart+4 : payloadStart+8])
				byteRate = binary.LittleEndian.Uint32(head[payloadStart+8 : payloadStart+12])
				bitsPerSample = binary.LittleEndian.Uint16(head[payloadStart+14 : payloadStart+16])
			}
		case "data":
			dataOffset = int64(payloadStart)
			dataSize = chunkSize
		}
		if dataSize >= 0 && (byteRate > 0 || (sampleRate > 0 && numChannels > 0 && bitsPerSample >= 8)) {
			break
		}
		step := chunkSize
		if step%2 == 1 {
			step++
		}
		if step < 0 || int64(payloadStart)+step > int64(len(head)) {
			break
		}
		offset = payloadStart + int(step)
	}

	var effectiveByteRate uint64
	if audioFormat == 1 &&
		sampleRate >= minAudioSampleRate && sampleRate <= maxAudioSampleRate &&
		numChannels >= 1 && numChannels <= 16 &&
		bitsPerSample >= 8 && bitsPerSample <= 64 && bitsPerSample%8 == 0 {
		effectiveByteRate = uint64(sampleRate) * uint64(numChannels) * uint64(bitsPerSample/8)
	} else if byteRate > 0 && uint64(byteRate) <= maxAudioSampleRate*16*4 {
		effectiveByteRate = uint64(byteRate)
	}
	if effectiveByteRate == 0 {
		return 0, false
	}

	availBytes := totalBytes - dataOffset
	if dataOffset == 0 && totalBytes > 44 {
		availBytes = totalBytes - 44
	}
	if availBytes <= 0 {
		return 0, false
	}
	// Clamp forged or streaming WAV data sizes to actual decoded bytes.
	if dataSize <= 0 || dataSize == math.MaxUint32 || dataSize > availBytes {
		dataSize = availBytes
	}
	return float64(dataSize) / float64(effectiveByteRate), true
}
