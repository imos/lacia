package web

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/imos/lacia-system/internal/effect/network"
)

const (
	albOIDCData = "X-Amzn-Oidc-Data"
	maxALBToken = 24 << 10
	maxALBKeys  = 16
)

var albSigner = regexp.MustCompile(`^arn:aws:elasticloadbalancing:([a-z]{2}(-[a-z]+)+-[0-9]{1,2}):[0-9]{12}:loadbalancer/app/[A-Za-z0-9-]{1,32}/[a-f0-9]{16}$`)

// ALBOwnerConfig pins the ALB, issuer and application, and either the
// owner's signed email or the SHA-256 of their signed subject.
type ALBOwnerConfig struct {
	Signer        string
	Client        string
	Issuer        string
	Email         string
	SubjectSHA256 string `json:"subject_sha256,omitempty"`
}

// ALBOwner verifies the existing ALB login without receiving its credentials.
type ALBOwner struct {
	config ALBOwnerConfig
	region string
	fetch  func(context.Context, string, string) ([]byte, error)
	mu     sync.Mutex
	keys   map[string]*ecdsa.PublicKey
}

func NewALBOwner(config ALBOwnerConfig) (*ALBOwner, error) {
	region := signerRegion(config.Signer)
	hash := config.SubjectSHA256
	if region == "" || !validALBClient(config.Client) || !validALBIssuer(config.Issuer) ||
		config.Email == "" && hash == "" || config.Email != "" && !validALBEmail(config.Email) ||
		hash != "" && !validALBSubjectHash(hash) {
		return nil, errors.New("ALBの署名者ARN、クライアントID、発行元とご本人のメールアドレスか利用者IDのSHA-256を指定してください")
	}
	return &ALBOwner{config: config, region: region, fetch: network.ALBPublicKey}, nil
}

func signerRegion(signer string) string {
	if m := albSigner.FindStringSubmatch(signer); m != nil && len(m[1]) <= 32 {
		return m[1]
	}
	return ""
}

func validALBClient(client string) bool {
	return client != "" && len(client) <= 512 && !strings.ContainsAny(client, " \t\r\n")
}

func validALBIssuer(issuer string) bool {
	u, err := url.Parse(issuer)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil &&
		u.RawQuery == "" && !u.ForceQuery && !strings.Contains(issuer, "#")
}

func validALBEmail(email string) bool {
	local, domain, found := strings.Cut(email, "@")
	return found && local != "" && domain != "" && len(email) <= 320 && !strings.ContainsAny(email, " \t\r\n") && !strings.Contains(domain, "@")
}

func validALBSubjectHash(hash string) bool {
	decoded, err := hex.DecodeString(hash)
	return err == nil && len(decoded) == sha256.Size && hash == strings.ToLower(hash)
}

// Verify authenticates only requests from the pinned ALB login as the owner.
func (a *ALBOwner) Verify(r *http.Request) bool {
	metadata, failure := a.inspect(r, true)
	if failure != "" {
		return false
	}
	if a.config.SubjectSHA256 != "" {
		return metadata.SubjectSHA256 == a.config.SubjectSHA256
	}
	return metadata.EmailMatches
}

// ALBOwnerMetadata contains facts derived after verifying the signature.
// The signed email, raw subject and credentials are excluded. SubjectSHA256
// is a stable identifier kept out of routine request logs.
type ALBOwnerMetadata struct {
	Signer        string
	Client        string
	Issuer        string
	EmailMatches  bool
	EmailStatus   string
	SubjectSHA256 string
}

// ALBOwnerFailure names a check without including values from the request.
type ALBOwnerFailure string

// InspectALBOwner checks an AWS signature to diagnose an installation. It
// does not pin a particular ALB or app and is never an authorization decision.
func InspectALBOwner(r *http.Request, region, expectedEmail string) (ALBOwnerMetadata, bool) {
	metadata, failure := DiagnoseALBOwner(r, region, expectedEmail)
	return metadata, failure == ""
}

// DiagnoseALBOwner reports the stage that failed. It verifies an AWS
// signature but does not pin a particular ALB or app for authorization.
func DiagnoseALBOwner(r *http.Request, region, expectedEmail string) (ALBOwnerMetadata, ALBOwnerFailure) {
	a := ALBOwner{config: ALBOwnerConfig{Email: expectedEmail}, region: region, fetch: network.ALBPublicKey}
	return a.inspect(r, false)
}

// Signed reports whether the request carries an unexpired assertion signed
// for the pinned ALB, application and issuer, whoever signed in there. A
// caller inside the cluster can write any Host header, but not this
// signature. When it fails, the reason names the check that failed.
func (a *ALBOwner) Signed(r *http.Request) (bool, ALBOwnerFailure) {
	_, _, failure := a.signed(r, true)
	return failure == "", failure
}

func (a *ALBOwner) inspect(r *http.Request, pin bool) (ALBOwnerMetadata, ALBOwnerFailure) {
	metadata, claims, failure := a.signed(r, pin)
	if failure != "" {
		return ALBOwnerMetadata{}, failure
	}
	return a.identity(claims, metadata, pin)
}

// signed checks the assertion, its signature and expiry, and returns the
// claims for the identity checks to read.
func (a *ALBOwner) signed(r *http.Request, pin bool) (ALBOwnerMetadata, albObject, ALBOwnerFailure) {
	empty := ALBOwnerMetadata{}
	values := r.Header.Values(albOIDCData)
	if len(values) == 0 {
		return empty, nil, "missing"
	}
	if len(values) != 1 {
		return empty, nil, "multiple"
	}
	if len(values[0]) > maxALBToken || strings.Count(values[0], ".") != 2 {
		return empty, nil, "format"
	}
	headerPart, payloadAndSig, _ := strings.Cut(values[0], ".")
	payloadPart, sigPart, _ := strings.Cut(payloadAndSig, ".")
	header := parseALBObject(headerPart)
	kid, signer, client, issuer := header.text("kid"), header.text("signer"), header.text("client"), header.text("iss")
	region := signerRegion(signer)
	switch {
	case header == nil:
		return empty, nil, "header"
	case header.text("alg") != "ES256":
		return empty, nil, "algorithm"
	case region == "":
		return empty, nil, "signer"
	case region != a.region:
		return empty, nil, "region"
	case !validALBClient(client):
		return empty, nil, "client"
	case !validALBIssuer(issuer):
		return empty, nil, "issuer"
	case !network.ALBKeyCoordinates(a.region, kid):
		return empty, nil, "key-id"
	case pin && (signer != a.config.Signer || client != a.config.Client || issuer != a.config.Issuer):
		return empty, nil, "pin"
	}
	var expires json.Number
	if json.Unmarshal(header["exp"], &expires) != nil {
		return empty, nil, "expiry"
	}
	exp, err := expires.Int64()
	if err != nil || time.Now().Unix() >= exp {
		return empty, nil, "expiry"
	}
	claims := parseALBObject(payloadPart)
	if claims == nil {
		return empty, nil, "claims"
	}
	sig, err := decodeALBPart(sigPart)
	if err != nil || len(sig) != 64 {
		return empty, nil, "format"
	}
	key, failure := a.key(r.Context(), kid)
	if failure != "" {
		return empty, nil, failure
	}
	digest := sha256.Sum256([]byte(headerPart + "." + payloadPart))
	if !ecdsa.Verify(key, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return empty, nil, "signature"
	}
	if time.Now().Unix() >= exp {
		return empty, nil, "expiry"
	}
	if claims.text("sub") == "" {
		return empty, nil, "claims"
	}
	return ALBOwnerMetadata{Signer: signer, Client: client, Issuer: issuer}, claims, ""
}

func (a *ALBOwner) identity(claims albObject, metadata ALBOwnerMetadata, pin bool) (ALBOwnerMetadata, ALBOwnerFailure) {
	subject := claims.text("sub")
	if subject == "" {
		return ALBOwnerMetadata{}, "claims"
	}
	email := claims.text("email")
	_, hasEmail := claims["email"]
	verified, known := claims["email_verified"]
	if known && string(verified) != "true" {
		return ALBOwnerMetadata{EmailStatus: "unverified"}, "email"
	}
	switch {
	case !hasEmail:
		metadata.EmailStatus = "missing"
	case !validALBEmail(email):
		return ALBOwnerMetadata{EmailStatus: "invalid"}, "claims"
	case email == a.config.Email:
		metadata.EmailStatus, metadata.EmailMatches = "matches", true
	case pin && a.config.Email == "" && a.config.SubjectSHA256 != "":
		metadata.EmailStatus = "present"
	default:
		return ALBOwnerMetadata{EmailStatus: "mismatch"}, "email"
	}
	hash := sha256.Sum256([]byte(subject))
	metadata.SubjectSHA256 = hex.EncodeToString(hash[:])
	return metadata, ""
}

func decodeALBPart(part string) ([]byte, error) {
	if strings.ContainsAny(part, "\r\n") {
		return nil, errors.New("ALBのデータに改行が含まれています")
	}
	if strings.HasSuffix(part, "=") {
		return base64.URLEncoding.Strict().DecodeString(part)
	}
	return base64.RawURLEncoding.Strict().DecodeString(part)
}

type albObject map[string]json.RawMessage

func (o albObject) text(field string) string {
	var value string
	if json.Unmarshal(o[field], &value) != nil {
		return ""
	}
	return value
}

// Go normally permits duplicate keys. Read the exact spelling of claim names
// and reject ambiguous repeated fields before trusting any one value.
func parseALBObject(part string) albObject {
	data, err := decodeALBPart(part)
	if err != nil || !utf8.Valid(data) {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	fields := albObject{}
	seen := map[string]bool{}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil
		}
		field := token.(string)
		key := strings.ToLower(field)
		if seen[key] {
			return nil
		}
		seen[key] = true
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return nil
		}
		fields[field] = value
	}
	if _, err := dec.Token(); err != nil {
		return nil
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil
	}
	return fields
}

func (a *ALBOwner) key(ctx context.Context, kid string) (*ecdsa.PublicKey, ALBOwnerFailure) {
	a.mu.Lock()
	key := a.keys[kid]
	a.mu.Unlock()
	if key != nil {
		return key, ""
	}
	body, err := a.fetch(ctx, a.region, kid)
	if err != nil {
		return nil, "key-fetch"
	}
	block, rest := pem.Decode(body)
	if block == nil || block.Type != "PUBLIC KEY" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, "key-parse"
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	key, ok := pub.(*ecdsa.PublicKey)
	if err != nil || !ok || key.Curve != elliptic.P256() {
		return nil, "key-parse"
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.keys) == maxALBKeys {
		clear(a.keys)
	}
	if a.keys == nil {
		a.keys = make(map[string]*ecdsa.PublicKey)
	}
	a.keys[kid] = key
	return key, ""
}
