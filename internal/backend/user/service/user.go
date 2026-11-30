package service

import (
	"context"
	"fmt"
	"sync"

	"github.com/go-playground/validator/v10"
	"github.com/rs/zerolog/log"
	"github.com/samber/do/v2"

	"go-backend/internal/backend/user"
	"go-backend/pkg/id"
	"go-backend/pkg/myerr"
)

type HashMaster interface {
	HashPassword(string) (string, error)
	Compare(string, string) bool
}

type Repo interface {
	GetByLogin(context.Context, user.Login) (user.User, error)
	Create(context.Context, user.User) error
	GetAll(context.Context) ([]user.User, error)
	GetByID(context.Context, id.ID[user.User]) (user.User, error)
}

type Service struct {
	lock        sync.RWMutex
	hash        HashMaster
	subscribers []user.Subscriber
	userRepo    Repo
	validator   *validator.Validate
}

func Register(i do.Injector) {
	do.Provide(i, func(i do.Injector) (*Service, error) {
		return NewService(do.MustInvoke[Repo](i), do.MustInvoke[HashMaster](i)), nil
	})
}

func NewService(userRepo Repo, hash HashMaster) *Service {
	return &Service{
		lock:        sync.RWMutex{},
		hash:        hash,
		subscribers: []user.Subscriber{},
		userRepo:    userRepo,
		validator:   validator.New(),
	}
}

func (s *Service) Create(ctx context.Context, options user.CreateOptions) (user.User, error) {
	s.lock.Lock()
	defer s.lock.Unlock()

	_, err := s.userRepo.GetByLogin(ctx, options.Login)
	if err == nil {
		return user.User{}, fmt.Errorf("%w: user exists", myerr.ErrAlreadyExists)
	}

	if err = s.validator.StructCtx(ctx, options); err != nil {
		return user.User{}, fmt.Errorf("%w: %w", myerr.ErrInvalidArgument, err)
	}

	hash, err := s.hash.HashPassword(options.Password)
	if err != nil {
		return user.User{}, fmt.Errorf("can't hash user password: %w", err)
	}

	newUser := user.User{
		ID:           id.NewID[user.User](),
		Role:         user.RoleUser,
		Login:        options.Login,
		PasswordHash: user.Hash(hash),
	}

	if err = s.userRepo.Create(ctx, newUser); err != nil {
		return user.User{}, fmt.Errorf("can't save user to storage: %w", err)
	}

	for _, sub := range s.subscribers {
		err = sub.HandleUserCreated(ctx, newUser)
		if err != nil {
			log.Err(err).Msg("subscriber on creating user")
		}
	}

	return newUser, nil
}

func (s *Service) ValidatePassword(ctx context.Context, login user.Login, pass string) (user.User, error) {
	s.lock.RLock()
	defer s.lock.RUnlock()

	attemptedUser, err := s.userRepo.GetByLogin(ctx, login)
	if err != nil {
		return user.User{}, fmt.Errorf("failed to get user from repo: %w", err)
	}

	if !s.hash.Compare(pass, string(attemptedUser.PasswordHash)) {
		log.Error().Str("login", string(attemptedUser.Login)).Msg("wrong password")
		return user.User{}, user.ErrAuthorizationFailure
	}

	return attemptedUser, nil
}

func (s *Service) GetAllUsers(ctx context.Context) ([]user.User, error) {
	s.lock.RLock()
	defer s.lock.RUnlock()

	users, err := s.userRepo.GetAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("can't get user list from database: %w", err)
	}

	return users, nil
}

func (s *Service) GetByID(ctx context.Context, userID id.ID[user.User]) (user.User, error) {
	s.lock.RLock()
	defer s.lock.RUnlock()

	model, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return model, fmt.Errorf("can't get user from storage: %w", err)
	}

	return model, nil
}

func (s *Service) RegisterSubscriber(subscriber user.Subscriber) {
	s.lock.Lock()
	defer s.lock.Unlock()

	s.subscribers = append(s.subscribers, subscriber)
}
