package provider

import "testing"

func TestGatewayTimeoutIsRetryable(t *testing.T) {
	if !IsRetryable(&HTTPStatusError{StatusCode: 504}) {
		t.Fatal("gateway timeout must be retryable")
	}
}
