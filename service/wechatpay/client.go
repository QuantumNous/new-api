// Package wechatpay is the single point for WeChat Pay APIv3 request signing,
// response/callback verification and callback decryption. It follows the
// official Go tool class wxpay_utility
// (https://pay.weixin.qq.com/doc/v3/merchant/4015119334) adapted to project
// conventions: JSON goes through common.Marshal/Unmarshal, requests carry
// explicit timeouts, and the main/backup API domains are both used.
package wechatpay

import (
	"bytes"
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	PrimaryHost = "https://api.mch.weixin.qq.com"
	BackupHost  = "https://api2.mch.weixin.qq.com"

	// requestTimeout bounds the whole API exchange (connect + read), so a
	// stalled connection cannot block the caller indefinitely.
	requestTimeout = 15 * time.Second

	// NotificationTimestampTolerance rejects verification of responses or
	// callbacks whose timestamp is older than 5 minutes (per official tool
	// class behavior).
	NotificationTimestampTolerance = 5 * time.Minute

	WechatPayTimestamp = "Wechatpay-Timestamp"
	WechatPayNonce     = "Wechatpay-Nonce"
	WechatPaySignature = "Wechatpay-Signature"
	WechatPaySerial    = "Wechatpay-Serial"
	RequestID          = "Request-Id"
)

// primaryHost and backupHost mirror the two official API domains. They are
// variables so tests can point requests at a local server; production code
// never changes them.
var (
	primaryHost = PrimaryHost
	backupHost  = BackupHost
)

// MchConfig holds the merchant credentials used to sign requests and verify
// responses. PrivateKey and PublicKey are parsed once when the client is
// built, so every call re-reads the configured PEM files and picks up config
// changes without a restart.
type MchConfig struct {
	MchId             string
	CertificateSerial string
	PrivateKey        *rsa.PrivateKey
	PublicKeyId       string
	PublicKey         *rsa.PublicKey
}

// LoadMchConfig builds an MchConfig from file paths.
func LoadMchConfig(mchId, certificateSerial, privateKeyPath, publicKeyId, publicKeyPath string) (*MchConfig, error) {
	privateKey, err := loadPrivateKeyWithPath(privateKeyPath)
	if err != nil {
		return nil, err
	}
	publicKey, err := loadPublicKeyWithPath(publicKeyPath)
	if err != nil {
		return nil, err
	}
	return &MchConfig{
		MchId:             mchId,
		CertificateSerial: certificateSerial,
		PrivateKey:        privateKey,
		PublicKeyId:       publicKeyId,
		PublicKey:         publicKey,
	}, nil
}

func loadPrivateKeyWithPath(path string) (*rsa.PrivateKey, error) {
	keyBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read merchant private key file: %w", err)
	}
	block, _ := pem.Decode(keyBytes)
	if block == nil {
		return nil, errors.New("decode private key error")
	}
	if block.Type != "PRIVATE KEY" {
		return nil, errors.New("the kind of PEM should be PRIVATE KEY")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse private key error: %w", err)
	}
	privateKey, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("not an RSA private key")
	}
	return privateKey, nil
}

func loadPublicKeyWithPath(path string) (*rsa.PublicKey, error) {
	keyBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read wechatpay public key file: %w", err)
	}
	block, _ := pem.Decode(keyBytes)
	if block == nil {
		return nil, errors.New("decode public key error")
	}
	if block.Type != "PUBLIC KEY" {
		return nil, errors.New("the kind of PEM should be PUBLIC KEY")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse public key error: %w", err)
	}
	publicKey, ok := key.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("not an RSA public key")
	}
	return publicKey, nil
}

// generateNonce returns a 32-character random string of letters and digits.
func generateNonce() (string, error) {
	const (
		nonceSymbols = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
		nonceLength  = 32
	)
	buf := make([]byte, nonceLength)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	symbolsByteLength := byte(len(nonceSymbols))
	for i := range buf {
		buf[i] = nonceSymbols[buf[i]%symbolsByteLength]
	}
	return string(buf), nil
}

// signSHA256WithRSA signs the source string with the merchant private key.
func signSHA256WithRSA(source string, privateKey *rsa.PrivateKey) (string, error) {
	if privateKey == nil {
		return "", errors.New("private key should not be nil")
	}
	hashed := sha256.Sum256([]byte(source))
	signature, err := rsa.SignPKCS1v15(rand.Reader, privateKey, crypto.SHA256, hashed[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(signature), nil
}

// VerifySHA256WithRSA verifies a signature with the WeChat Pay public key.
func VerifySHA256WithRSA(source, signature string, publicKey *rsa.PublicKey) error {
	if publicKey == nil {
		return errors.New("public key should not be nil")
	}
	sigBytes, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return errors.New("signature is not base64 encoded")
	}
	hashed := sha256.Sum256([]byte(source))
	return rsa.VerifyPKCS1v15(publicKey, crypto.SHA256, hashed[:], sigBytes)
}

// buildAuthorization builds the WECHATPAY2-SHA256-RSA2048 Authorization header
// value for a request.
func buildAuthorization(config *MchConfig, method, canonicalURL string, body []byte) (string, error) {
	const (
		signatureMessageFormat = "%s\n%s\n%d\n%s\n%s\n"
		headerAuthorizationFmt = "WECHATPAY2-SHA256-RSA2048 mchid=\"%s\",nonce_str=\"%s\",timestamp=\"%d\",serial_no=\"%s\",signature=\"%s\""
	)
	nonce, err := generateNonce()
	if err != nil {
		return "", err
	}
	timestamp := time.Now().Unix()
	message := fmt.Sprintf(signatureMessageFormat, method, canonicalURL, timestamp, nonce, string(body))
	signature, err := signSHA256WithRSA(message, config.PrivateKey)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(headerAuthorizationFmt, config.MchId, nonce, timestamp, config.CertificateSerial, signature), nil
}

// validateSignature verifies the Wechatpay-* headers of a response or callback
// against its body. Rejects expired timestamps and a serial that does not
// match the configured WeChat Pay public key ID (signature probe traffic is
// verified like any other request and simply fails here when invalid).
func validateSignature(config *MchConfig, headers http.Header, body []byte) error {
	timestampStr := headers.Get(WechatPayTimestamp)
	serialNo := headers.Get(WechatPaySerial)
	signature := headers.Get(WechatPaySignature)
	nonce := headers.Get(WechatPayNonce)

	timestamp, err := strconv.ParseInt(timestampStr, 10, 64)
	if err != nil {
		return errors.New("invalid timestamp")
	}
	if time.Since(time.Unix(timestamp, 0)) > NotificationTimestampTolerance {
		return fmt.Errorf("timestamp expired: %d", timestamp)
	}
	if serialNo != config.PublicKeyId {
		return fmt.Errorf("serial mismatch: got %s, expected %s", serialNo, config.PublicKeyId)
	}
	message := fmt.Sprintf("%s\n%s\n%s\n", timestampStr, nonce, string(body))
	if err := VerifySHA256WithRSA(message, signature, config.PublicKey); err != nil {
		return fmt.Errorf("invalid signature: %w", err)
	}
	return nil
}

// decryptAES256GCM decrypts a callback resource with the APIv3 key.
func decryptAES256GCM(aesKey, associatedData, nonce, ciphertext string) (string, error) {
	decodedCiphertext, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher([]byte(aesKey))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	plaintext, err := gcm.Open(nil, []byte(nonce), decodedCiphertext, []byte(associatedData))
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}

// Client calls WeChat Pay APIv3 endpoints with signing, response
// verification, timeouts and main/backup domain failover for network errors.
type Client struct {
	config     *MchConfig
	apiV3Key   string
	httpClient *http.Client
}

// NewClient builds a Client. apiV3Key decrypts callback notifications.
func NewClient(config *MchConfig, apiV3Key string) *Client {
	return &Client{
		config:   config,
		apiV3Key: apiV3Key,
		httpClient: &http.Client{
			Timeout: requestTimeout,
		},
	}
}

// ApiException is a definitive API failure: the request reached WeChat Pay and
// was rejected with a non-2xx status. Branch on StatusCode and ErrorCode, never
// on ErrorMessage (messages are changeable copy).
type ApiException struct {
	StatusCode   int
	ErrorCode    string
	ErrorMessage string
	RequestID    string
}

func (e *ApiException) Error() string {
	return fmt.Sprintf("wechatpay api error: status=%d code=%s message=%s request_id=%s", e.StatusCode, e.ErrorCode, e.ErrorMessage, e.RequestID)
}

func newApiException(statusCode int, headers http.Header, body []byte) error {
	ex := &ApiException{
		StatusCode: statusCode,
		RequestID:  headers.Get(RequestID),
	}
	errorBody := map[string]any{}
	if err := common.Unmarshal(body, &errorBody); err == nil {
		if code, ok := errorBody["code"].(string); ok {
			ex.ErrorCode = code
		}
		if message, ok := errorBody["message"].(string); ok {
			ex.ErrorMessage = message
		}
	}
	return ex
}

// AsApiException extracts an *ApiException from err when present.
func AsApiException(err error) (*ApiException, bool) {
	var ex *ApiException
	if errors.As(err, &ex) {
		return ex, true
	}
	return nil, false
}

// do sends a signed request and returns the response. Network-level failures
// are retried once on the backup domain; definitive HTTP rejections are
// returned as *ApiException without retry. extraHeaders (for example a
// Wechatpay-Serial header for interfaces with encrypted fields) are set on
// every attempt.
func (c *Client) do(ctx context.Context, method, requestPath string, query url.Values, body []byte, extraHeaders http.Header) (statusCode int, headers http.Header, respBody []byte, err error) {
	send := func(host string) (int, http.Header, []byte, error) {
		reqURL, parseErr := url.Parse(host + requestPath)
		if parseErr != nil {
			return 0, nil, nil, parseErr
		}
		if len(query) > 0 {
			reqURL.RawQuery = query.Encode()
		}
		httpReq, reqErr := http.NewRequestWithContext(ctx, method, reqURL.String(), bytes.NewReader(body))
		if reqErr != nil {
			return 0, nil, nil, reqErr
		}
		httpReq.Header.Set("Accept", "application/json")
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("User-Agent", "new-api")
		for key, values := range extraHeaders {
			for _, value := range values {
				httpReq.Header.Set(key, value)
			}
		}
		authorization, authErr := buildAuthorization(c.config, method, reqURL.RequestURI(), body)
		if authErr != nil {
			return 0, nil, nil, authErr
		}
		httpReq.Header.Set("Authorization", authorization)

		httpResp, doErr := c.httpClient.Do(httpReq)
		if doErr != nil {
			return 0, nil, nil, doErr
		}
		defer httpResp.Body.Close()
		respBytes, readErr := io.ReadAll(httpResp.Body)
		if readErr != nil {
			return 0, nil, nil, readErr
		}
		return httpResp.StatusCode, httpResp.Header.Clone(), respBytes, nil
	}

	statusCode, headers, respBody, err = send(primaryHost)
	if err != nil {
		// The request may or may not have reached WeChat Pay. Retrying on the
		// backup domain is safe: callers reuse the same out_trade_no and
		// parameters, and idempotent handling on our side converges the result.
		statusCode, headers, respBody, err = send(backupHost)
	}
	return statusCode, headers, respBody, err
}

// call performs a signed request, verifies 2xx responses and returns an
// *ApiException for non-2xx answers. The WeChat Pay Request-ID and the
// response headers accompany every result for logging and signature
// verification.
func (c *Client) call(ctx context.Context, method, requestPath string, query url.Values, body []byte, extraHeaders http.Header) (respBody []byte, headers http.Header, requestID string, err error) {
	statusCode, headers, respBody, err := c.do(ctx, method, requestPath, query, body, extraHeaders)
	if err != nil {
		return nil, headers, headers.Get(RequestID), fmt.Errorf("wechatpay request failed: %w", err)
	}
	if statusCode >= 200 && statusCode < 300 {
		if err := validateSignature(c.config, headers, respBody); err != nil {
			return nil, headers, headers.Get(RequestID), fmt.Errorf("wechatpay response verification failed: %w", err)
		}
		return respBody, headers, headers.Get(RequestID), nil
	}
	return nil, headers, headers.Get(RequestID), newApiException(statusCode, headers, respBody)
}

// AmountInfo is the order amount block shared by prepay requests.
type AmountInfo struct {
	Total    int64  `json:"total"`
	Currency string `json:"currency"`
}

// NativePrepayRequest is the body of POST /v3/pay/transactions/native.
type NativePrepayRequest struct {
	Appid       string     `json:"appid"`
	Mchid       string     `json:"mchid"`
	Description string     `json:"description"`
	OutTradeNo  string     `json:"out_trade_no"`
	TimeExpire  string     `json:"time_expire"`
	NotifyUrl   string     `json:"notify_url"`
	Amount      AmountInfo `json:"amount"`
}

// NativePrepay creates a Native payment order and returns its code_url and
// the WeChat Pay Request-ID of the response.
func (c *Client) NativePrepay(ctx context.Context, req *NativePrepayRequest) (codeURL string, requestID string, err error) {
	body, err := common.Marshal(req)
	if err != nil {
		return "", "", err
	}
	respBody, _, requestID, err := c.call(ctx, http.MethodPost, "/v3/pay/transactions/native", nil, body, nil)
	if err != nil {
		return "", requestID, err
	}
	response := struct {
		CodeURL string `json:"code_url"`
	}{}
	if err := common.Unmarshal(respBody, &response); err != nil {
		return "", requestID, fmt.Errorf("parse native prepay response: %w", err)
	}
	return response.CodeURL, requestID, nil
}

// OrderQueryResponse is the 200 response of GET
// /v3/pay/transactions/out-trade-no/{out_trade_no}.
type OrderQueryResponse struct {
	Appid          string `json:"appid"`
	Mchid          string `json:"mchid"`
	OutTradeNo     string `json:"out_trade_no"`
	TransactionID  string `json:"transaction_id"`
	TradeType      string `json:"trade_type"`
	TradeState     string `json:"trade_state"`
	TradeStateDesc string `json:"trade_state_desc"`
	SuccessTime    string `json:"success_time"`
	Attach         string `json:"attach"`
	Amount         struct {
		Total         int64  `json:"total"`
		PayerTotal    int64  `json:"payer_total"`
		Currency      string `json:"currency"`
		PayerCurrency string `json:"payer_currency"`
	} `json:"amount"`
	Payer struct {
		Openid string `json:"openid"`
	} `json:"payer"`
}

// QueryOrderByOutTradeNo queries an order by the merchant order number and
// returns the response together with the WeChat Pay Request-ID.
func (c *Client) QueryOrderByOutTradeNo(ctx context.Context, outTradeNo string) (*OrderQueryResponse, string, error) {
	query := url.Values{}
	query.Set("mchid", c.config.MchId)
	respBody, _, requestID, err := c.call(ctx, http.MethodGet, "/v3/pay/transactions/out-trade-no/"+url.PathEscape(outTradeNo), query, nil, nil)
	if err != nil {
		return nil, requestID, err
	}
	response := &OrderQueryResponse{}
	if err := common.Unmarshal(respBody, response); err != nil {
		return nil, requestID, fmt.Errorf("parse order query response: %w", err)
	}
	return response, requestID, nil
}

// CloseOrder closes an unpaid order. A successful close returns 204 with no
// body, which call() handles as a verified 2xx response.
func (c *Client) CloseOrder(ctx context.Context, outTradeNo string) (requestID string, err error) {
	body, err := common.Marshal(map[string]string{"mchid": c.config.MchId})
	if err != nil {
		return "", err
	}
	_, _, requestID, err = c.call(ctx, http.MethodPost, "/v3/pay/transactions/out-trade-no/"+url.PathEscape(outTradeNo)+"/close", nil, body, nil)
	return requestID, err
}

// Notification is a parsed callback notification. The resource fields are the
// decrypted transaction body.
type Notification struct {
	ID           string `json:"id"`
	EventType    string `json:"event_type"`
	ResourceType string `json:"resource_type"`
	Summary      string `json:"summary"`
	Resource     struct {
		OriginalType   string `json:"original_type"`
		Algorithm      string `json:"algorithm"`
		Ciphertext     string `json:"ciphertext"`
		AssociatedData string `json:"associated_data"`
		Nonce          string `json:"nonce"`
	} `json:"resource"`
	Transaction *TransactionNotification
}

// TransactionNotification is the decrypted business data of a
// TRANSACTION.SUCCESS callback.
type TransactionNotification struct {
	Appid         string `json:"appid"`
	Mchid         string `json:"mchid"`
	OutTradeNo    string `json:"out_trade_no"`
	TransactionID string `json:"transaction_id"`
	TradeType     string `json:"trade_type"`
	TradeState    string `json:"trade_state"`
	SuccessTime   string `json:"success_time"`
	Attach        string `json:"attach"`
	Amount        struct {
		Total    int64  `json:"total"`
		Currency string `json:"currency"`
	} `json:"amount"`
}

// ParseNotification verifies the callback signature, decrypts the resource and
// returns the transaction data. Any verification or decryption failure is an
// error: callers must answer 4xx/5xx so WeChat Pay retries.
func (c *Client) ParseNotification(headers http.Header, body []byte) (*Notification, error) {
	if err := validateSignature(c.config, headers, body); err != nil {
		return nil, fmt.Errorf("notification verification failed: %w", err)
	}
	notification := &Notification{}
	if err := common.Unmarshal(body, notification); err != nil {
		return nil, fmt.Errorf("parse notification: %w", err)
	}
	if notification.Resource.Algorithm != "AEAD_AES_256_GCM" {
		return nil, fmt.Errorf("unsupported notification algorithm: %s", notification.Resource.Algorithm)
	}
	if notification.Resource.OriginalType != "transaction" {
		return nil, fmt.Errorf("unsupported original type: %s", notification.Resource.OriginalType)
	}
	plaintext, err := decryptAES256GCM(
		c.apiV3Key,
		notification.Resource.AssociatedData,
		notification.Resource.Nonce,
		notification.Resource.Ciphertext,
	)
	if err != nil {
		return nil, fmt.Errorf("notification decrypt failed: %w", err)
	}
	transaction := &TransactionNotification{}
	if err := common.Unmarshal([]byte(plaintext), transaction); err != nil {
		return nil, fmt.Errorf("parse notification transaction: %w", err)
	}
	notification.Transaction = transaction
	return notification, nil
}

// ValidateNotifyURL reports whether a configured notify_url has the shape
// WeChat Pay requires: a full https URL without query parameters.
func ValidateNotifyURL(raw string) error {
	if raw == "" {
		return errors.New("notify_url is empty")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("notify_url is not a valid URL: %w", err)
	}
	if parsed.Scheme != "https" {
		return errors.New("notify_url must use https")
	}
	if parsed.Host == "" {
		return errors.New("notify_url must be an absolute URL")
	}
	if parsed.RawQuery != "" {
		return errors.New("notify_url must not carry query parameters")
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "localhost" || strings.HasPrefix(host, "127.") || strings.HasPrefix(host, "192.168.") || strings.HasPrefix(host, "10.") {
		return errors.New("notify_url must be publicly reachable")
	}
	return nil
}

// EncryptSensitiveField encrypts a sensitive field with the WeChat Pay public
// key (RSAES-OAEP, SHA-1) per the official APIv3 sensitive field encryption
// guide (https://pay.weixin.qq.com/doc/v3/merchant/4013053257).
func (c *Client) EncryptSensitiveField(plaintext string) (string, error) {
	if c.config == nil || c.config.PublicKey == nil {
		return "", errors.New("wechatpay public key is not configured")
	}
	ciphertext, err := rsa.EncryptOAEP(sha1.New(), rand.Reader, c.config.PublicKey, []byte(plaintext), nil)
	if err != nil {
		return "", fmt.Errorf("encrypt sensitive field: %w", err)
	}
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

// decryptWithPrivateKey decrypts a sensitive field with the merchant API
// private key (RSAES-OAEP, SHA-1) per the official APIv3 decryption guide
// (https://pay.weixin.qq.com/doc/v3/merchant/4013053265).
func decryptWithPrivateKey(privateKey *rsa.PrivateKey, ciphertext string) (string, error) {
	cipherBytes, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", fmt.Errorf("decode ciphertext: %w", err)
	}
	plaintext, err := rsa.DecryptOAEP(sha1.New(), rand.Reader, privateKey, cipherBytes, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt sensitive field: %w", err)
	}
	return string(plaintext), nil
}

// ValidateResponse verifies a WeChat Pay response or callback signature
// against the configured WeChat Pay public key. It is the exported entry of
// the same verification used by every request and callback, exposed for
// signature self-tests (official tool class parity).
func (c *Client) ValidateResponse(headers http.Header, body []byte) error {
	if c.config == nil {
		return errors.New("wechatpay config is not initialized")
	}
	return validateSignature(c.config, headers, body)
}

// EchoSelfTestResult is the outcome of the official POST /v3/security/echo
// signature and encryption self-test (doc 4014551946). RawBody and RawHeaders
// carry the verified response so callers can run tamper checks through
// ValidateResponse.
type EchoSelfTestResult struct {
	EchoMessage          string
	EncryptedEchoMessage string
	DecryptedEchoMessage string
	RawBody              []byte
	RawHeaders           http.Header
}

// EchoSelfTest calls POST /v3/security/echo with the project's signing and
// response verification, sending encryptedEchoMessage (encrypted with the
// WeChat Pay public key) for the encryption round trip. The returned
// EncryptedEchoMessage is WeChat Pay's re-encryption of the plaintext with
// the merchant certificate; DecryptedEchoMessage is it decrypted with the
// merchant private key and must equal the original plaintext.
func (c *Client) EchoSelfTest(ctx context.Context, echoMessage, encryptedEchoMessage string) (*EchoSelfTestResult, string, error) {
	request := struct {
		EchoMessage          string `json:"echo_message"`
		EncryptedEchoMessage string `json:"encrypted_echo_message,omitempty"`
	}{EchoMessage: echoMessage, EncryptedEchoMessage: encryptedEchoMessage}
	body, err := common.Marshal(request)
	if err != nil {
		return nil, "", err
	}
	extraHeaders := http.Header{}
	extraHeaders.Set(WechatPaySerial, c.config.PublicKeyId)
	respBody, headers, requestID, err := c.call(ctx, http.MethodPost, "/v3/security/echo", nil, body, extraHeaders)
	if err != nil {
		return nil, requestID, err
	}
	response := struct {
		EchoMessage          string `json:"echo_message"`
		EncryptedEchoMessage string `json:"encrypted_echo_message"`
	}{}
	if err := common.Unmarshal(respBody, &response); err != nil {
		return nil, requestID, fmt.Errorf("parse echo response: %w", err)
	}
	if response.EchoMessage != echoMessage {
		return nil, requestID, fmt.Errorf("echo message mismatch: got %q, expected %q", response.EchoMessage, echoMessage)
	}
	decrypted := ""
	if response.EncryptedEchoMessage != "" {
		decrypted, err = decryptWithPrivateKey(c.config.PrivateKey, response.EncryptedEchoMessage)
		if err != nil {
			return nil, requestID, err
		}
	}
	return &EchoSelfTestResult{
		EchoMessage:          response.EchoMessage,
		EncryptedEchoMessage: response.EncryptedEchoMessage,
		DecryptedEchoMessage: decrypted,
		RawBody:              respBody,
		RawHeaders:           headers,
	}, requestID, nil
}
