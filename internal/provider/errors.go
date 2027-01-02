package provider

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
)

// ErrorClass is a stable, low-cardinality classification for provider failures.
// It is safe to include in diagnostics and logs because it never contains
// response bodies, request content, or credentials.
type ErrorClass string

const (
	ErrorClassAuth               ErrorClass = "auth"
	ErrorClassRateLimit          ErrorClass = "rate_limit"
	ErrorClassTimeout            ErrorClass = "timeout"
	ErrorClassNetwork            ErrorClass = "network"
	ErrorClassServer             ErrorClass = "server"
	ErrorClassBadRequest         ErrorClass = "bad_request"
	ErrorClassNotFound           ErrorClass = "not_found"
	ErrorClassContextLength      ErrorClass = "context_length"
	ErrorClassUnsupportedFeature ErrorClass = "unsupported_capability"
	ErrorClassCanceled           ErrorClass = "canceled"
	ErrorClassUnknown            ErrorClass = "unknown"
)

// ClassifyError maps a provider error to a stable diagnostic category.
func ClassifyError(err error) ErrorClass {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.Canceled) {
		return ErrorClassCanceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrorClassTimeout
	}
	var unsupported *UnsupportedCapabilityError
	if errors.As(err, &unsupported) {
		return ErrorClassUnsupportedFeature
	}
	var httpErr *HTTPStatusError
	if errors.As(err, &httpErr) {
		lowerBody := strings.ToLower(httpErr.Body)
		if strings.Contains(lowerBody, "context length") ||
			strings.Contains(lowerBody, "context window") ||
			strings.Contains(lowerBody, "maximum context") ||
			strings.Contains(lowerBody, "too many tokens") ||
			strings.Contains(lowerBody, "token limit") {
			return ErrorClassContextLength
		}
		switch httpErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return ErrorClassAuth
		case http.StatusTooManyRequests:
			return ErrorClassRateLimit
		case http.StatusRequestTimeout, http.StatusGatewayTimeout:
			return ErrorClassTimeout
		case http.StatusNotFound:
			return ErrorClassNotFound
		case http.StatusBadRequest, http.StatusUnprocessableEntity:
			return ErrorClassBadRequest
		}
		if httpErr.StatusCode >= 500 || httpErr.StatusCode == 529 {
			return ErrorClassServer
		}
		return ErrorClassUnknown
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		if netErr.Timeout() {
			return ErrorClassTimeout
		}
		return ErrorClassNetwork
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return ErrorClassNetwork
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return ErrorClassNetwork
	}
	return ErrorClassUnknown
}
