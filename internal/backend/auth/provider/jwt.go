package provider

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"fmt"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/samber/do/v2"

	"go-backend/internal/backend/auth"
	"go-backend/internal/backend/auth/service"
	"go-backend/internal/backend/user"
	"go-backend/pkg/id"
)

const (
	userIDClaim    = "sub"
	roleClaim      = "rol"
	expiresClaim   = "exp"
	notBeforeClaim = "nbf"
	tokenIDClaim   = "jti"
	deviceIDClaim  = "did"
	typeClaim      = "typ"
)

type TokenType string

const (
	AccessTokenType  TokenType = "access"
	RefreshTokenType TokenType = "refresh"
)

var (
	errNotRefreshToken = errors.New("non refresh token passed")
	errNotAccessToken  = errors.New("non access token passed")
	errNoTokenID       = errors.New("token id is not passed")
	errNoDeviceID      = errors.New("device id is not passed")
	errNoRole          = errors.New("role is not passed")
)

type JWTProvider struct {
	privateKey *ecdsa.PrivateKey
}

// Register provides the JWT provider as the auth service's TokenEncoder, signing with the *ecdsa.PrivateKey that
// main provides.
func Register(i do.Injector) {
	do.Provide(i, func(i do.Injector) (service.TokenEncoder, error) {
		return NewJWT(do.MustInvoke[*ecdsa.PrivateKey](i)), nil
	})
}

func NewJWT(privateKey *ecdsa.PrivateKey) *JWTProvider {
	return &JWTProvider{privateKey: privateKey}
}

func (p *JWTProvider) EncodeAccessToken(_ context.Context, token auth.AccessTokenOptions) (
	auth.EncodedAccessToken,
	error,
) {
	accessToken := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		userIDClaim:    token.UserID.String(),
		roleClaim:      token.Role.String(),
		expiresClaim:   token.Expires.UTC().Unix(),
		tokenIDClaim:   token.ID.String(),
		deviceIDClaim:  token.DeviceID,
		notBeforeClaim: token.IssuedAt.UTC().Unix(),
		typeClaim:      AccessTokenType,
	})

	encoded, err := accessToken.SignedString(p.privateKey)
	if err != nil {
		return "", fmt.Errorf("can't encode access token with EcDSA: %w", err)
	}

	return auth.EncodedAccessToken(encoded), nil
}

func (p *JWTProvider) EncodeRefreshToken(_ context.Context, token auth.RefreshTokenOptions) (
	auth.EncodedRefreshToken,
	error,
) {
	refreshToken := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		userIDClaim:    token.UserID.String(),
		expiresClaim:   jwt.NewNumericDate(token.Expires.UTC()),
		notBeforeClaim: jwt.NewNumericDate(token.IssuedAt.UTC()),
		tokenIDClaim:   token.ID.String(),
		deviceIDClaim:  token.DeviceID,
		typeClaim:      RefreshTokenType,
	})

	encoded, err := refreshToken.SignedString(p.privateKey)
	if err != nil {
		return "", fmt.Errorf("can't encode refresh token with EcDSA: %w", err)
	}

	return auth.EncodedRefreshToken(encoded), err
}

func (p *JWTProvider) DecodeRefreshToken(_ context.Context, encoded auth.EncodedRefreshToken) (
	auth.RefreshTokenOptions,
	error,
) {
	var claims jwt.MapClaims
	var opts auth.RefreshTokenOptions

	_, err := jwt.ParseWithClaims(string(encoded), &claims, func(_ *jwt.Token) (any, error) {
		return &p.privateKey.PublicKey, nil
	})
	switch {
	case errors.Is(err, jwt.ErrTokenExpired):
		return auth.RefreshTokenOptions{}, fmt.Errorf("%w: refresh token", auth.ErrTokenExpired)
	case errors.Is(err, jwt.ErrTokenUsedBeforeIssued):
		return auth.RefreshTokenOptions{}, fmt.Errorf("%w: refresh token", auth.ErrTokenNotActive)
	case err != nil:
		return auth.RefreshTokenOptions{}, fmt.Errorf("can't verify token: %w", err)
	}

	tokenType, passed := claims[typeClaim].(string)
	if !passed {
		return auth.RefreshTokenOptions{}, errNotRefreshToken
	}

	if tokenType != string(RefreshTokenType) {
		return auth.RefreshTokenOptions{}, errNotRefreshToken
	}

	rawTokenID, passed := claims[tokenIDClaim].(string)
	if !passed {
		return auth.RefreshTokenOptions{}, errNoTokenID
	}

	tokenID, err := uuid.Parse(rawTokenID)
	if err != nil {
		return opts, fmt.Errorf("can't decode token ID: %w", err)
	}
	sub, err := claims.GetSubject()
	if err != nil {
		return opts, fmt.Errorf("can't get subject claim: %w", err)
	}

	userID, err := uuid.Parse(sub)
	if err != nil {
		return opts, fmt.Errorf("can't parse user ID: %w", err)
	}
	expires, err := claims.GetExpirationTime()
	if err != nil {
		return opts, fmt.Errorf("can't get expiration time: %w", err)
	}
	issuedAt, err := claims.GetNotBefore()
	if err != nil {
		return opts, fmt.Errorf("can't get not before claim: %w", err)
	}

	rawDeviceID, passed := claims[deviceIDClaim].(string)
	if !passed {
		return opts, errNoDeviceID
	}

	return auth.RefreshTokenOptions{
		TokenID: auth.TokenID[auth.RefreshToken]{
			ID:       id.ID[auth.RefreshToken]{UUID: tokenID},
			UserID:   id.ID[user.User]{UUID: userID},
			DeviceID: auth.DeviceID(rawDeviceID),
		},
		Expires:  expires.Time,
		IssuedAt: issuedAt.Time,
	}, nil
}

func (p *JWTProvider) DecodeAccessToken(_ context.Context, encoded auth.EncodedAccessToken) (
	auth.AccessTokenOptions,
	error,
) {
	var claims jwt.MapClaims

	_, err := jwt.ParseWithClaims(string(encoded), &claims, func(_ *jwt.Token) (interface{}, error) {
		return &p.privateKey.PublicKey, nil
	})

	switch {
	case errors.Is(err, jwt.ErrTokenExpired):
		return auth.AccessTokenOptions{}, fmt.Errorf("%w: access token", auth.ErrTokenExpired)
	case errors.Is(err, jwt.ErrTokenUsedBeforeIssued):
		return auth.AccessTokenOptions{}, fmt.Errorf("%w: access token", auth.ErrTokenNotActive)
	case err != nil:
		return auth.AccessTokenOptions{}, fmt.Errorf("JWT EcDSA decoding: %w", err)
	}

	rawTokenID, passed := claims[tokenIDClaim].(string)
	if !passed {
		return auth.AccessTokenOptions{}, errNoTokenID
	}

	tokenType, passed := claims[typeClaim].(string)
	if !passed {
		return auth.AccessTokenOptions{}, errNotAccessToken
	}

	if tokenType != string(AccessTokenType) {
		return auth.AccessTokenOptions{}, errNotAccessToken
	}

	tokenID, err := uuid.Parse(rawTokenID)
	if err != nil {
		return auth.AccessTokenOptions{}, fmt.Errorf("can't decode token ID: %w", err)
	}
	sub, err := claims.GetSubject()
	if err != nil {
		return auth.AccessTokenOptions{}, fmt.Errorf("can't get subject claim: %w", err)
	}
	userID, err := uuid.Parse(sub)
	if err != nil {
		return auth.AccessTokenOptions{}, fmt.Errorf("can't parse user ID: %w", err)
	}
	expires, err := claims.GetExpirationTime()
	if err != nil {
		return auth.AccessTokenOptions{}, fmt.Errorf("can't get expiration time: %w", err)
	}
	issuedAt, err := claims.GetNotBefore()
	if err != nil {
		return auth.AccessTokenOptions{}, fmt.Errorf("can't get not before claim: %w", err)
	}
	rawRole, passed := claims[roleClaim].(string)
	if !passed {
		return auth.AccessTokenOptions{}, errNoRole
	}
	role, err := user.ParseRole(rawRole)
	if err != nil {
		return auth.AccessTokenOptions{}, fmt.Errorf("can't parse user role: %w", err)
	}

	rawDeviceID, passed := claims[deviceIDClaim].(string)
	if !passed {
		return auth.AccessTokenOptions{}, errNoDeviceID
	}

	return auth.AccessTokenOptions{
		Role: role,
		TokenID: auth.TokenID[auth.AccessToken]{
			ID:       id.ID[auth.AccessToken]{UUID: tokenID},
			UserID:   id.ID[user.User]{UUID: userID},
			DeviceID: auth.DeviceID(rawDeviceID),
		},
		Expires:  expires.Time,
		IssuedAt: issuedAt.Time,
	}, nil
}
