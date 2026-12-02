package agent

import "testing"

func TestKubectlFailureClassification(t *testing.T) {
	for text, want := range map[string]ConnectionFailure{
		`failed to refresh token: oauth2: "invalid_grant" "fixture-secret"`: RefreshRejected,
		"cannot reach refresh token endpoint: timeout":                      Network,
		"x509: certificate has expired":                                     TLS,
		"Error from server (Forbidden)":                                     Permission,
		"config.lock: operation not permitted":                              Configuration,
		"error: You must be logged in to the server (Unauthorized)":         ClusterAuth,
		"invalid_grant without an OAuth refresh failure":                    Unknown,
	} {
		var out FailureOutput
		out.Write([]byte(text[:len(text)/2]))
		out.Write([]byte(text[len(text)/2:] + "\n"))
		if got := out.Code(); got != want {
			t.Errorf("%q classified as %q, want %q", text, got, want)
		}
	}
}
