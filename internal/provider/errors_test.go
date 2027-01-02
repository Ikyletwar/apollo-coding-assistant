package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
)

func TestClassifyError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want ErrorClass
	}{
		{"nil", nil, ""},
		{"canceled", context.Canceled, ErrorClassCanceled},
		{"timeout", context.DeadlineExceeded, ErrorClassTimeout},
		{"unsupported", &UnsupportedCapabilityError{Provider: "p", Model: "m", Capability: "x"}, ErrorClassUnsupportedFeature},
		{"auth401", &HTTPStatusError{StatusCode: 401, Body: "invalid key"}, ErrorClassAuth},
		{"auth403", &HTTPStatusError{StatusCode: 403}, ErrorClassAuth},
		{"ratelimit", &HTTPStatusError{StatusCode: 429}, ErrorClassRateLimit},
		{"timeout504", &HTTPStatusError{StatusCode: 504}, ErrorClassTimeout},
		{"notfound", &HTTPStatusError{StatusCode: 404}, ErrorClassNotFound},
		{"badrequest", &HTTPStatusError{StatusCode: 400, Body: "bad schema"}, ErrorClassBadRequest},
		{"context", &HTTPStatusError{StatusCode: 400, Body: "maximum context length exceeded"}, ErrorClassContextLength},
		{"server500", &HTTPStatusError{StatusCode: 500}, ErrorClassServer},
		{"overload529", &HTTPStatusError{StatusCode: 529}, ErrorClassServer},
		{"eof", io.ErrUnexpectedEOF, ErrorClassNetwork},
		{"dns", &net.DNSError{Err: "no such host", Name: "example.invalid"}, ErrorClassNetwork},
		{"wrapped", fmt.Errorf("wrapped: %w", &HTTPStatusError{StatusCode: 503}), ErrorClassServer},
		{"unknown", errors.New("random failure"), ErrorClassUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyError(tc.err); got != tc.want {
				t.Fatalf("ClassifyError(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}
