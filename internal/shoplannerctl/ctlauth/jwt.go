package ctlauth

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const jwtParts = 3

// expiry reads the exp claim of a JWT without verifying its signature: the
// client only needs to know when to stop sending the token, the server judges it.
func expiry(token string) (time.Time, error) {
	parts := strings.Split(token, ".")
	if len(parts) != jwtParts {
		return time.Time{}, fmt.Errorf("%w: expected %d parts, got %d", ErrMalformedToken, jwtParts, len(parts))
	}

	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: decode payload: %w", ErrMalformedToken, err)
	}

	var claims struct {
		Exp *float64 `json:"exp"`
	}

	if err := json.Unmarshal(raw, &claims); err != nil {
		return time.Time{}, fmt.Errorf("%w: parse payload: %w", ErrMalformedToken, err)
	}

	if claims.Exp == nil {
		return time.Time{}, fmt.Errorf("%w: no exp claim", ErrMalformedToken)
	}

	return time.Unix(int64(*claims.Exp), 0), nil
}
