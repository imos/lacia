package network

import (
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"time"
)

var albRegion = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]{1,2}$`)
var albKeyID = regexp.MustCompile(`^[a-fA-F0-9]{8}(-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$`)

// ALBKeyCoordinates accepts only a commercial AWS region and an ALB key ID.
func ALBKeyCoordinates(region, kid string) bool {
	return len(region) <= 32 && albRegion.MatchString(region) && albKeyID.MatchString(kid)
}

// ALBPublicKey fetches an Application Load Balancer's signing key from the
// dedicated AWS endpoint. No caller supplies a URL or any credentials.
func ALBPublicKey(ctx context.Context, region, kid string) ([]byte, error) {
	if !ALBKeyCoordinates(region, kid) {
		return nil, errors.New("ALBの公開鍵を取得するための指定が正しくありません")
	}
	endpoint := albPublicKeyPrefix + region + ".amazonaws.com/" + kid
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := SameSite(3 * time.Second).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("AWSからALBの公開鍵を取得できませんでした")
	}
	const maxKeySize = 4096
	key, err := io.ReadAll(io.LimitReader(resp.Body, maxKeySize+1))
	if err != nil || len(key) > maxKeySize {
		return nil, errors.New("AWSから届いたALBの公開鍵を読み取れませんでした")
	}
	return key, nil
}
