package agent

import (
	"errors"
	"strings"
)

type ConnectionFailure string

const (
	RefreshRejected ConnectionFailure = "refresh_rejected"
	ClusterAuth     ConnectionFailure = "cluster_auth"
	Permission      ConnectionFailure = "permission"
	TLS             ConnectionFailure = "tls"
	Network         ConnectionFailure = "network"
	Configuration   ConnectionFailure = "configuration"
	Unknown         ConnectionFailure = "unknown"
)

func (f ConnectionFailure) Error() string { return string(f) }

func Failure(err error) ConnectionFailure {
	var f ConnectionFailure
	if errors.As(err, &f) {
		return f
	}
	return Unknown
}

// ClassifyKubectlOutput returns only fixed reason codes. Never keep or report
// the original output: an authentication helper can emit credentials.
func ClassifyKubectlOutput(line string) ConnectionFailure {
	line = strings.ToLower(line)
	switch {
	case strings.Contains(line, "x509") || strings.Contains(line, "tls handshake") || strings.Contains(line, "certificate has expired"):
		return TLS
	case strings.Contains(line, "operation not permitted") || strings.Contains(line, "permission denied"):
		return Configuration
	case strings.Contains(line, "failed to refresh token") && strings.Contains(line, "invalid_grant"):
		return RefreshRejected
	case strings.Contains(line, "forbidden"):
		return Permission
	case strings.Contains(line, "unauthorized") || strings.Contains(line, "must be logged in") || strings.Contains(line, "provide credentials"):
		return ClusterAuth
	case strings.Contains(line, "timeout") || strings.Contains(line, "no such host") || strings.Contains(line, "connection refused") || strings.Contains(line, "network is unreachable"):
		return Network
	case strings.Contains(line, "context was not found") || strings.Contains(line, "current-context") || strings.Contains(line, "address already in use"):
		return Configuration
	default:
		return Unknown
	}
}

// FailureOutput retains only the highest-priority classified line. Buffers
// split subprocess writes before classifying, up to the size of a normal line.
type FailureOutput struct {
	code ConnectionFailure
	line []byte
}

func (o *FailureOutput) Write(p []byte) (int, error) {
	for _, b := range p {
		if b == '\n' {
			o.readLine()
			o.line = o.line[:0]
		} else if len(o.line) < 8192 {
			o.line = append(o.line, b)
		}
	}
	return len(p), nil
}

func (o *FailureOutput) readLine() {
	if f := ClassifyKubectlOutput(string(o.line)); f != Unknown && (o.code == "" || f == RefreshRejected) {
		o.code = f
	}
}

func (o *FailureOutput) Code() ConnectionFailure {
	o.readLine()
	if o.code == "" {
		return Unknown
	}
	return o.code
}
