package kitutil

import (
	"crypto/tls"
	"errors"
	"net"
	"net/url"
	"regexp"
)

const NetworkErrorMessage = "Network connection failed or server not responding"

// Some SDKs, plugin errors and stored failure reasons have already formatted
// the error. Recognize socket, DNS, Redis redirect and net/http diagnostics
// before returning any portion of them (including request URLs and secrets).
var networkDiagnostic = regexp.MustCompile(`(?i)\b(?:dial|read|write|accept|connect|proxyconnect) (?:tcp[46]?|udp[46]?|unix(?:gram|packet)?)\b` +
	`|\bdial failed to (?:wss?|https?)://|\b(?:connect|getaddrinfo|getnameinfo) (?:ECONNREFUSED|ECONNRESET|ETIMEDOUT|ENOTFOUND|EAI_AGAIN|EHOSTUNREACH|ENETUNREACH)\b` +
	`|\b(?:failed to|unable to|could not|cannot) connect to (?:server at |host )?["']?(?:[a-z0-9.-]+:[0-9]+|(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b|(?:rediss?|https?|wss?)://)` +
	`|\blookup \S+(?: on \S+|: (?:no such host|server misbehaving|i/o timeout))` +
	`|\b[a-z][a-z0-9.-]*:[0-9]+(?:\s*:\s*|\s+)(?:connect(?:ion)?|i/o timeout|no route|unreachable|timed out)\b` +
	`|\b(?:get|head|post|put|patch|delete|options|connect|parse) "(?:https?|wss?|rediss?|socks5h?)://[^"]*":` +
	`|\b(?:moved|ask) [0-9]+ \S+:[0-9]+|\bx509:` +
	`|\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}:[0-9]+\b|\[[a-f0-9:.]*:[a-f0-9:.]*(?:%[^\]\s]+)?\]:[0-9]+\b`)

// PublicErrorText projects an already formatted failure for a client. Use
// it on error fields only, including old records read from storage.
func PublicErrorText(message string) string {
	if networkDiagnostic.MatchString(message) {
		return NetworkErrorMessage
	}
	return message
}

// IsNetworkError recognizes wrapped transport failures before formatting
// discards the error type. A url.Error may include credentials in its URL
// even when the underlying error only says EOF or deadline exceeded.
func IsNetworkError(err error) bool {
	if err == nil {
		return false
	}
	var urlErr *url.Error
	var opErr *net.OpError
	var dnsErr *net.DNSError
	var addrErr *net.AddrError
	var tlsErr *tls.CertificateVerificationError
	return errors.As(err, &urlErr) || errors.As(err, &opErr) || errors.As(err, &dnsErr) ||
		errors.As(err, &addrErr) || errors.As(err, &tlsErr) || networkDiagnostic.MatchString(err.Error())
}
