package wechatpay

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testAPIv3Key = "0123456789abcdef0123456789abcdef"

// writePEMFiles writes an RSA private key and a public key to temp files and
// returns the paths.
func writePEMFiles(t *testing.T, privateKey *rsa.PrivateKey, publicKey *rsa.PublicKey) (privatePath, publicPath string) {
	t.Helper()
	dir := t.TempDir()

	privateBytes, err := x509.MarshalPKCS8PrivateKey(privateKey)
	require.NoError(t, err)
	privatePath = filepath.Join(dir, "apiclient_key.pem")
	require.NoError(t, os.WriteFile(privatePath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateBytes}), 0o600))

	publicBytes, err := x509.MarshalPKIXPublicKey(publicKey)
	require.NoError(t, err)
	publicPath = filepath.Join(dir, "pub.pem")
	require.NoError(t, os.WriteFile(publicPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicBytes}), 0o600))
	return privatePath, publicPath
}

func buildTestConfig(t *testing.T) (*MchConfig, *rsa.PrivateKey) {
	t.Helper()
	merchantKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	wechatPayKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privatePath, publicPath := writePEMFiles(t, merchantKey, &wechatPayKey.PublicKey)
	config, err := LoadMchConfig("1900000001", "SERIAL123456", privatePath, "PUB_KEY_ID_TEST", publicPath)
	require.NoError(t, err)
	return config, wechatPayKey
}

func signTestBody(t *testing.T, key *rsa.PrivateKey, timestampStr, nonce, body string) string {
	t.Helper()
	message := fmt.Sprintf("%s\n%s\n%s\n", timestampStr, nonce, body)
	signature, err := signSHA256WithRSA(message, key)
	require.NoError(t, err)
	return signature
}

func aesGCMEncrypt(t *testing.T, plaintext, associatedData, nonce string) string {
	t.Helper()
	block, err := aes.NewCipher([]byte(testAPIv3Key))
	require.NoError(t, err)
	gcm, err := cipher.NewGCM(block)
	require.NoError(t, err)
	return base64.StdEncoding.EncodeToString(gcm.Seal(nil, []byte(nonce), []byte(plaintext), []byte(associatedData)))
}

func TestLoadMchConfigRejectsWrongPEM(t *testing.T) {
	dir := t.TempDir()
	notKeyPath := filepath.Join(dir, "not_a_key.pem")
	require.NoError(t, os.WriteFile(notKeyPath, []byte("not a pem"), 0o600))

	_, err := LoadMchConfig("1", "SERIAL", notKeyPath, "PUB_KEY_ID_TEST", notKeyPath)
	require.Error(t, err)
}

func TestSignVerifyRoundTrip(t *testing.T) {
	merchantKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	message := "POST\n/v3/pay/transactions/native\n1700000000\nnonce123\n{\"body\":true}\n"
	signature, err := signSHA256WithRSA(message, merchantKey)
	require.NoError(t, err)

	require.NoError(t, VerifySHA256WithRSA(message, signature, &merchantKey.PublicKey))

	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	assert.Error(t, VerifySHA256WithRSA(message, signature, &otherKey.PublicKey))
	assert.Error(t, VerifySHA256WithRSA(message+"tampered", signature, &merchantKey.PublicKey))
	assert.Error(t, VerifySHA256WithRSA(message, "not-base64!", &merchantKey.PublicKey))
}

func TestValidateSignature(t *testing.T) {
	config, wechatPayKey := buildTestConfig(t)
	body := `{"code_url":"weixin://wxpay/bizpayurl/up?pr=test"}`

	buildHeaders := func(timestampStr, nonce, signature string) http.Header {
		headers := http.Header{}
		headers.Set(WechatPayTimestamp, timestampStr)
		headers.Set(WechatPayNonce, nonce)
		headers.Set(WechatPaySerial, config.PublicKeyId)
		headers.Set(WechatPaySignature, signature)
		return headers
	}
	now := strconv.Itoa(int(time.Now().Unix()))

	t.Run("valid signature passes", func(t *testing.T) {
		headers := buildHeaders(now, "nonce123", signTestBody(t, wechatPayKey, now, "nonce123", body))
		require.NoError(t, validateSignature(config, headers, []byte(body)))
	})

	t.Run("tampered body fails", func(t *testing.T) {
		headers := buildHeaders(now, "nonce123", signTestBody(t, wechatPayKey, now, "nonce123", body))
		assert.Error(t, validateSignature(config, headers, []byte(body+"x")))
	})

	t.Run("serial mismatch fails", func(t *testing.T) {
		headers := buildHeaders(now, "nonce123", signTestBody(t, wechatPayKey, now, "nonce123", body))
		headers.Set(WechatPaySerial, "OTHER_SERIAL")
		assert.Error(t, validateSignature(config, headers, []byte(body)))
	})

	t.Run("expired timestamp fails", func(t *testing.T) {
		old := strconv.Itoa(int(time.Now().Add(-10 * time.Minute).Unix()))
		headers := buildHeaders(old, "nonce123", signTestBody(t, wechatPayKey, old, "nonce123", body))
		assert.Error(t, validateSignature(config, headers, []byte(body)))
	})

	t.Run("signature probe traffic fails verification", func(t *testing.T) {
		headers := buildHeaders(now, "nonce123", "WECHATPAY/SIGNTEST/c0k+ZP6cSbveFpn0U5Bhq1Evz0A0rmmhGyuFXGqAtrlspDr3wrmaeauXJT6YYD4OmnDi767TImhRdV9hdmU0T5ZVfkOB/zka3mYthkxJ9V6UMoI")
		assert.Error(t, validateSignature(config, headers, []byte(body)))
	})
}

func TestParseNotificationRoundTrip(t *testing.T) {
	config, wechatPayKey := buildTestConfig(t)

	transaction := `{"appid":"wx_test","mchid":"1900000001","out_trade_no":"WP1T1700000000000Abc123","transaction_id":"42000000000000000001","trade_type":"NATIVE","trade_state":"SUCCESS","success_time":"2018-06-08T10:34:56+08:00","amount":{"total":1000,"currency":"CNY"}}`
	nonce := "nonce_notify"
	associatedData := "transaction"
	notificationBody := fmt.Sprintf(`{"id":"EV-20240601112233","create_time":"2018-06-08T10:34:56+08:00","resource_type":"encrypt-resource","event_type":"TRANSACTION.SUCCESS","summary":"支付成功","resource":{"original_type":"transaction","algorithm":"AEAD_AES_256_GCM","ciphertext":"%s","associated_data":"%s","nonce":"%s"}}`,
		aesGCMEncrypt(t, transaction, associatedData, nonce), associatedData, nonce)

	buildHeaders := func() http.Header {
		now := strconv.Itoa(int(time.Now().Unix()))
		headers := http.Header{}
		headers.Set(WechatPayTimestamp, now)
		headers.Set(WechatPayNonce, "nonce_notify_hdr")
		headers.Set(WechatPaySerial, config.PublicKeyId)
		headers.Set(WechatPaySignature, signTestBody(t, wechatPayKey, now, "nonce_notify_hdr", notificationBody))
		return headers
	}

	client := NewClient(config, testAPIv3Key)
	notification, err := client.ParseNotification(buildHeaders(), []byte(notificationBody))
	require.NoError(t, err)
	require.NotNil(t, notification.Transaction)
	assert.Equal(t, "WP1T1700000000000Abc123", notification.Transaction.OutTradeNo)
	assert.Equal(t, "42000000000000000001", notification.Transaction.TransactionID)
	assert.Equal(t, "SUCCESS", notification.Transaction.TradeState)
	assert.Equal(t, int64(1000), notification.Transaction.Amount.Total)

	t.Run("wrong APIv3 key fails decryption", func(t *testing.T) {
		wrongKeyClient := NewClient(config, "ffffffffffffffffffffffffffffffff")
		_, err := wrongKeyClient.ParseNotification(buildHeaders(), []byte(notificationBody))
		assert.Error(t, err)
	})

	t.Run("invalid signature fails", func(t *testing.T) {
		headers := buildHeaders()
		headers.Set(WechatPaySignature, "WECHATPAY/SIGNTEST/"+headers.Get(WechatPaySignature))
		_, err := client.ParseNotification(headers, []byte(notificationBody))
		assert.Error(t, err)
	})

	t.Run("unsupported algorithm fails", func(t *testing.T) {
		unsupported := fmt.Sprintf(`{"id":"EV-20240601112233","resource_type":"encrypt-resource","event_type":"TRANSACTION.SUCCESS","resource":{"original_type":"transaction","algorithm":"AES_256","ciphertext":"%s","associated_data":"%s","nonce":"%s"}}`,
			aesGCMEncrypt(t, transaction, associatedData, nonce), associatedData, nonce)
		now := strconv.Itoa(int(time.Now().Unix()))
		headers := http.Header{}
		headers.Set(WechatPayTimestamp, now)
		headers.Set(WechatPayNonce, "h2")
		headers.Set(WechatPaySerial, config.PublicKeyId)
		headers.Set(WechatPaySignature, signTestBody(t, wechatPayKey, now, "h2", unsupported))
		_, err := client.ParseNotification(headers, []byte(unsupported))
		assert.Error(t, err)
	})
}

func TestValidateNotifyURL(t *testing.T) {
	testCases := []struct {
		name    string
		url     string
		wantErr bool
	}{
		{name: "public https url passes", url: "https://pay.example.com/api/wechatpay/notify"},
		{name: "empty fails", url: "", wantErr: true},
		{name: "http fails", url: "http://pay.example.com/notify", wantErr: true},
		{name: "query params fail", url: "https://pay.example.com/notify?a=1", wantErr: true},
		{name: "localhost fails", url: "https://localhost/notify", wantErr: true},
		{name: "loopback ip fails", url: "https://127.0.0.1/notify", wantErr: true},
		{name: "private network fails", url: "https://192.168.1.10/notify", wantErr: true},
		{name: "relative path fails", url: "/api/notify", wantErr: true},
		{name: "not a url fails", url: "not-a-url", wantErr: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateNotifyURL(tc.url)
			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// TestNativePrepayRequestBodyShape pins the request body to the API document
// field names (and exercises the project JSON wrapper).
func TestNativePrepayRequestBodyShape(t *testing.T) {
	request := &NativePrepayRequest{
		Appid:       "wx_test",
		Mchid:       "1900000001",
		Description: "Account top-up: 10 CNY",
		OutTradeNo:  "WP1T1700000000000Abc123",
		TimeExpire:  "2018-06-08T10:49:56+08:00",
		NotifyUrl:   "https://pay.example.com/api/wechatpay/notify",
		Amount:      AmountInfo{Total: 1000, Currency: "CNY"},
	}
	body, err := common.Marshal(request)
	require.NoError(t, err)
	unmarshaled := map[string]any{}
	require.NoError(t, common.Unmarshal(body, &unmarshaled))
	assert.Equal(t, "wx_test", unmarshaled["appid"])
	assert.Equal(t, "CNY", unmarshaled["amount"].(map[string]any)["currency"])
}

func TestEncryptSensitiveFieldRoundTrip(t *testing.T) {
	config, wechatPayKey := buildTestConfig(t)
	client := NewClient(config, testAPIv3Key)

	plaintext := "sensitive-field-测试"
	cipher, err := client.EncryptSensitiveField(plaintext)
	require.NoError(t, err)
	assert.NotEmpty(t, cipher)

	decrypted, err := decryptWithPrivateKey(wechatPayKey, cipher)
	require.NoError(t, err)
	assert.Equal(t, plaintext, decrypted)

	wrongKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	_, err = decryptWithPrivateKey(wrongKey, cipher)
	assert.Error(t, err)
}

// parseAuthorizationFields splits a WECHATPAY2-SHA256-RSA2048 Authorization
// header into its key/value fields.
func parseAuthorizationFields(authorization string) map[string]string {
	fields := map[string]string{}
	parts := strings.SplitN(authorization, " ", 2)
	if len(parts) != 2 {
		return fields
	}
	for _, pair := range strings.Split(parts[1], ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if ok {
			fields[key] = strings.Trim(value, `"`)
		}
	}
	return fields
}

// verifyAuthorization verifies the request signature like WeChat Pay does,
// with the merchant certificate public key.
func verifyAuthorization(t *testing.T, merchantKey *rsa.PrivateKey, method, requestURI, authorization string, body []byte) error {
	t.Helper()
	fields := parseAuthorizationFields(authorization)
	message := fmt.Sprintf("%s\n%s\n%s\n%s\n%s\n",
		method, requestURI, fields["timestamp"], fields["nonce_str"], string(body))
	return VerifySHA256WithRSA(message, fields["signature"], &merchantKey.PublicKey)
}

func TestEchoSelfTest(t *testing.T) {
	config, wechatPayKey := buildTestConfig(t)
	client := NewClient(config, testAPIv3Key)

	plaintext := "echo-plaintext-测试"
	cipher, err := client.EncryptSensitiveField(plaintext)
	require.NoError(t, err)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/v3/security/echo", r.URL.RequestURI())
		require.Equal(t, config.PublicKeyId, r.Header.Get(WechatPaySerial))

		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NoError(t, verifyAuthorization(t, config.PrivateKey, r.Method, r.URL.RequestURI(), r.Header.Get("Authorization"), body))

		var request struct {
			EchoMessage          string `json:"echo_message"`
			EncryptedEchoMessage string `json:"encrypted_echo_message"`
		}
		require.NoError(t, common.Unmarshal(body, &request))
		require.Equal(t, cipher, request.EncryptedEchoMessage)

		// WeChat Pay decrypts the merchant ciphertext and re-encrypts the
		// plaintext with the merchant certificate public key.
		decrypted, err := decryptWithPrivateKey(wechatPayKey, request.EncryptedEchoMessage)
		require.NoError(t, err)
		require.Equal(t, plaintext, decrypted)
		reEncrypted, err := rsa.EncryptOAEP(sha1.New(), rand.Reader, &config.PrivateKey.PublicKey, []byte(plaintext), nil)
		require.NoError(t, err)

		respBody := []byte(fmt.Sprintf(`{"echo_message":"%s","encrypted_echo_message":"%s"}`,
			request.EchoMessage, base64.StdEncoding.EncodeToString(reEncrypted)))
		now := strconv.Itoa(int(time.Now().Unix()))
		nonce := "echo_nonce"
		w.Header().Set(WechatPayTimestamp, now)
		w.Header().Set(WechatPayNonce, nonce)
		w.Header().Set(WechatPaySerial, config.PublicKeyId)
		w.Header().Set(WechatPaySignature, signTestBody(t, wechatPayKey, now, nonce, string(respBody)))
		w.Header().Set(RequestID, "EchoRequestID")
		_, _ = w.Write(respBody)
	}))
	defer server.Close()

	oldPrimary, oldBackup := primaryHost, backupHost
	primaryHost, backupHost = server.URL, server.URL
	t.Cleanup(func() { primaryHost, backupHost = oldPrimary, oldBackup })

	echoMessage := "new-api-echo-self-test"
	result, requestID, err := client.EchoSelfTest(context.Background(), echoMessage, cipher)
	require.NoError(t, err)
	assert.Equal(t, "EchoRequestID", requestID)
	assert.Equal(t, echoMessage, result.EchoMessage)
	assert.Equal(t, plaintext, result.DecryptedEchoMessage)
	assert.NotEmpty(t, result.EncryptedEchoMessage)

	// The untouched raw response passes project verification; a tampered
	// copy must be rejected.
	require.NoError(t, client.ValidateResponse(result.RawHeaders, result.RawBody))
	tampered := append(append([]byte{}, result.RawBody...), 'x')
	assert.Error(t, client.ValidateResponse(result.RawHeaders, tampered))
}
