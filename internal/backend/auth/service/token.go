package service

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"github.com/samber/do/v2"

	"go-backend/internal/backend/auth"
	"go-backend/internal/backend/user"
	userservice "go-backend/internal/backend/user/service"
	"go-backend/pkg/id"
	"go-backend/pkg/myerr"
)

type userService interface {
	ValidatePassword(context.Context, user.Login, string) (user.User, error)
	GetByID(context.Context, id.ID[user.User]) (user.User, error)
}

type TokenEncoder interface {
	EncodeAccessToken(context.Context, auth.AccessTokenOptions) (auth.EncodedAccessToken, error)
	EncodeRefreshToken(context.Context, auth.RefreshTokenOptions) (auth.EncodedRefreshToken, error)
	DecodeAccessToken(context.Context, auth.EncodedAccessToken) (auth.AccessTokenOptions, error)
	DecodeRefreshToken(context.Context, auth.EncodedRefreshToken) (auth.RefreshTokenOptions, error)
}

type Service struct {
	users   userService
	lock    sync.RWMutex
	options Options
	encoder TokenEncoder
	log     zerolog.Logger
}

type Options struct {
	AccessTokenExpires  time.Duration
	RefreshTokenExpires time.Duration
}

func Register(i do.Injector) {
	do.Provide(i, func(i do.Injector) (*Service, error) {
		return New(
			do.MustInvoke[zerolog.Logger](i),
			do.MustInvoke[*userservice.Service](i),
			do.MustInvoke[TokenEncoder](i),
			do.MustInvoke[Options](i),
		), nil
	})
}

func New(
	log zerolog.Logger,
	users userService,
	encoder TokenEncoder,
	options Options,
) *Service {
	return &Service{
		users:   users,
		lock:    sync.RWMutex{},
		options: options,
		encoder: encoder,
		log:     log.With().Str("component", "auth").Logger(),
	}
}

func (s *Service) Login(ctx context.Context, opts auth.Credentials) (
	auth.AccessToken, auth.RefreshToken, id.ID[user.User], error,
) {
	s.lock.Lock()
	defer s.lock.Unlock()

	loggedUser, err := s.users.ValidatePassword(ctx, opts.Login, opts.Password)
	if err != nil {
		return auth.AccessToken{}, auth.RefreshToken{}, id.ID[user.User]{}, fmt.Errorf(
			"%w: %w", myerr.ErrInvalidArgument, err,
		)
	}

	access, refresh, _, err := s.getNewTokens(ctx, loggedUser, opts.DeviceID)
	if err != nil {
		return access, refresh, id.ID[user.User]{}, err
	}

	return access, refresh, loggedUser.ID, err
}

func (s *Service) Refresh(ctx context.Context, encodedRefreshToken auth.EncodedRefreshToken) (
	auth.AccessToken,
	auth.RefreshToken,
	id.ID[user.User],
	error,
) {
	s.lock.Lock()
	defer s.lock.Unlock()

	s.log.Debug().Str("encoded", string(encodedRefreshToken)).Msg("refreshing token")

	opts, err := s.encoder.DecodeRefreshToken(ctx, encodedRefreshToken)
	if err != nil {
		return auth.AccessToken{}, auth.RefreshToken{}, id.ID[user.User]{}, fmt.Errorf("can't decode refresh token: %w", err)
	}

	s.log.Debug().Any("opts", opts).Msg("decoded token")

	if time.Now().UTC().Compare(opts.Expires.UTC()) != -1 {
		return auth.AccessToken{}, auth.RefreshToken{}, id.ID[user.User]{},
			fmt.Errorf("%w: refresh token", auth.ErrTokenExpired)
	}
	if time.Now().UTC().Compare(opts.IssuedAt.UTC()) != 1 {
		return auth.AccessToken{}, auth.RefreshToken{}, id.ID[user.User]{},
			fmt.Errorf("%w: refresh token", auth.ErrTokenNotActive)
	}

	loggedUser, err := s.users.GetByID(ctx, opts.UserID)
	if err != nil {
		return auth.AccessToken{}, auth.RefreshToken{}, id.ID[user.User]{},
			fmt.Errorf("can't get user %s: %w", opts.UserID, err)
	}

	s.log.Debug().Ctx(ctx).Any("user", loggedUser).Msg("identified user")

	return s.getNewTokens(ctx, loggedUser, opts.DeviceID)
}

func (s *Service) IsAccessTokenValid(ctx context.Context, encodedToken auth.EncodedAccessToken) (
	auth.AccessTokenOptions,
	error,
) {
	s.lock.RLock()
	defer s.lock.RUnlock()

	opts, err := s.encoder.DecodeAccessToken(ctx, encodedToken)
	if err != nil {
		return opts, fmt.Errorf("decoding access token failed: %w", err)
	}
	// Tokens are stateless: expiry and signature are checked by the encoder, and there
	// is no revocation store to consult.
	return opts, nil
}

// Logout is a no-op: issued tokens are stateless and cannot be revoked, they only
// expire. Kept so the REST layer keeps a place to call once revocation exists.
func (s *Service) Logout(_ context.Context, _ id.ID[user.User], _ auth.DeviceID) error {
	return nil
}

func (s *Service) getNewTokens(ctx context.Context, userModel user.User, deviceID auth.DeviceID) (
	auth.AccessToken,
	auth.RefreshToken,
	id.ID[user.User],
	error,
) {
	var err error

	accessToken := auth.AccessToken{
		AccessTokenOptions: auth.AccessTokenOptions{
			TokenID: auth.TokenID[auth.AccessToken]{
				ID:       id.NewID[auth.AccessToken](),
				UserID:   userModel.ID,
				DeviceID: deviceID,
			},
			Role:     userModel.Role,
			Expires:  time.Now().UTC().Add(s.options.AccessTokenExpires),
			IssuedAt: time.Now().UTC(),
		},
		State: auth.TokenState{
			Status: auth.TokenStatusActive,
		},
		SignedString: "",
	}

	refreshToken := auth.RefreshToken{
		RefreshTokenOptions: auth.RefreshTokenOptions{
			TokenID: auth.TokenID[auth.RefreshToken]{
				ID:       id.NewID[auth.RefreshToken](),
				UserID:   userModel.ID,
				DeviceID: deviceID,
			},
			Expires:  time.Now().UTC().Add(s.options.RefreshTokenExpires),
			IssuedAt: time.Now().UTC(),
		},
		State: auth.TokenState{
			Status: auth.TokenStatusActive,
		},
		SignedString: "",
	}

	accessToken.SignedString, err = s.encoder.EncodeAccessToken(ctx, accessToken.AccessTokenOptions)
	if err != nil {
		return auth.AccessToken{}, auth.RefreshToken{}, id.ID[user.User]{}, fmt.Errorf("can't encode token: %w", err)
	}

	refreshToken.SignedString, err = s.encoder.EncodeRefreshToken(ctx, refreshToken.RefreshTokenOptions)
	if err != nil {
		return auth.AccessToken{}, auth.RefreshToken{}, id.ID[user.User]{}, fmt.Errorf("can't encode token: %w", err)
	}

	return accessToken, refreshToken, userModel.ID, nil
}
