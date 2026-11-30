//nolint:cyclop // main is stronk
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"database/sql"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/samber/do/v2"

	authAPI "go-backend/internal/backend/auth/api"
	authService "go-backend/internal/backend/auth/service"
	authStructure "go-backend/internal/backend/auth/structure"
	"go-backend/internal/backend/config"
	favoritesAPI "go-backend/internal/backend/favorite/api"
	favoritesStructure "go-backend/internal/backend/favorite/structure"
	listAPI "go-backend/internal/backend/list/api"
	listStructure "go-backend/internal/backend/list/structure"
	productAPI "go-backend/internal/backend/product/api"
	productStructure "go-backend/internal/backend/product/structure"
	shopMapAPI "go-backend/internal/backend/shopmap/api"
	shopMapStructure "go-backend/internal/backend/shopmap/structure"
	swaggerAPI "go-backend/internal/backend/swagger/api"
	userAPI "go-backend/internal/backend/user/api"
	userStructure "go-backend/internal/backend/user/structure"
	"go-backend/pkg/bd"
)

// @version					0.0.1
// @title						ShoPlanner
// @BasePath					/api/v1
// @securityDefinitions.apikey	ApiKeyAuth
// @in							header
// @name						Auth

//nolint:funlen,gocognit // yes, main is stronk, as it should be
func main() {
	parentLogger := zerolog.New(newLogWriter()).With().Timestamp().Logger()
	zerolog.SetGlobalLevel(zerolog.InfoLevel)

	injector := do.NewWithOpts(&do.InjectorOpts{ //nolint
		HookAfterRegistration: []func(injector *do.Scope, serviceName string){
			func(_ *do.Scope, serviceName string) {
				parentLogger.Info().Str("service_name", serviceName).Msg("registered")
			},
		},
		HookAfterShutdown: []func(injector *do.Scope, serviceName string, err error){
			func(_ *do.Scope, serviceName string, err error) {
				parentLogger.Info().Str("service_name", serviceName).Err(err).Msg("shutdown")
			},
		},
		Logf: func(format string, args ...any) {
			parentLogger.Info().Msgf(format, args...)
		},
		HookBeforeRegistration: []func(scope *do.Scope, serviceName string){},
		HookBeforeInvocation:   []func(scope *do.Scope, serviceName string){},
		HookAfterInvocation:    []func(scope *do.Scope, serviceName string, err error){},
		HookBeforeShutdown:     []func(scope *do.Scope, serviceName string){},
	})

	configPath := flag.String("config", "/etc/backend.yaml", "path to config file")

	flag.Parse()

	ctx := context.Background()

	router := gin.New()
	router.Use(gin.Recovery())
	router.Use(gin.Logger())

	appCfg, err := config.ParseConfig(*configPath)
	if err != nil {
		parentLogger.Fatal().Err(err).Msg("can't load config")
	}
	parentLogger.Info().Any("config", appCfg).Msg("loaded")

	var listenCfg net.ListenConfig

	listener, err := listenCfg.Listen(
		ctx,
		appCfg.Service.Net,
		fmt.Sprintf("%s:%d", appCfg.Service.Host, appCfg.Service.Port),
	)
	if err != nil {
		parentLogger.Fatal().Err(err).Msg("can't start listening")
	}

	envCfg, err := config.ParseEnv(ctx)
	if err != nil {
		parentLogger.Fatal().Err(err).Msg("can't parse environment")
	}
	parentLogger.Info().Any("env", envCfg).Msg("loaded env")

	privateKey, err := os.ReadFile(envCfg.Auth.PrivateKeyPath)
	if err != nil {
		parentLogger.Err(err).Str("path", envCfg.Auth.PrivateKeyPath).Msg("failed to read private key file")
	}

	authPrivateKey, err := decodeECDSA(string(privateKey))
	if err != nil {
		parentLogger.Fatal().Err(err).Msg("can't parse private key for JWT tokens")
	}

	ctx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	db, err := sql.Open("sqlite3", envCfg.Database.Path)
	if err != nil {
		parentLogger.Fatal().Err(err).Msg("can't open database")
	}
	defer db.Close()

	do.ProvideValue(injector, ctx)
	do.ProvideValue(injector, db)
	do.ProvideValue(injector, bd.NewDB(db, parentLogger))
	do.ProvideValue(injector, parentLogger)
	do.ProvideValue(injector, authPrivateKey)
	do.ProvideValue(injector, authService.Options{
		AccessTokenExpires:  appCfg.Auth.AccessTokenLiveTime,
		RefreshTokenExpires: appCfg.Auth.RefreshTokenLiveTime,
	})
	do.ProvideValue(injector, authAPI.Public{RouterGroup: swaggerAPI.Init(router)})

	userStructure.Register(injector)
	authStructure.Register(injector)
	shopMapStructure.Register(injector)
	productStructure.Register(injector)
	favoritesStructure.Register(injector)
	listStructure.Register(injector)

	// Everything is lazy: building a handler builds its service and repo, a repo creates its tables when it is
	// built, and a handler mounts its routes when it is built. The order below is the table creation order —
	// user first, because favorite and list members reference users.
	invoke[*userAPI.Handler](injector, parentLogger)
	invoke[*authAPI.Handler](injector, parentLogger)
	invoke[*shopMapAPI.Handler](injector, parentLogger)
	invoke[*productAPI.ProductHandler](injector, parentLogger)
	invoke[*favoritesAPI.Handler](injector, parentLogger)
	invoke[*listAPI.Handler](injector, parentLogger)
	invoke[*listAPI.WebSocket](injector, parentLogger)

	go func() {
		if err = router.RunListener(listener); err != nil && ctx.Err() == nil {
			parentLogger.Fatal().Err(err).Msg("listener returns error")
		}
	}()

	// wait for signal from OS
	<-ctx.Done()

	parentLogger.Info().Msg("received interrupt signal")

	if err = listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		parentLogger.Error().Err(err).Msg("closing listener cause error")
	}

	parentLogger.Info().Msg("server stopped")
}

// invoke builds T (and, transitively, everything it depends on) and stops the process if that fails: do turns a
// panicking MustInvoke inside a provider into the returned error, so a repo that can't create its tables
// surfaces here with the whole invocation chain in the message.
func invoke[T any](injector do.Injector, log zerolog.Logger) {
	if _, err := do.Invoke[T](injector); err != nil {
		log.Fatal().Err(err).Str("service", do.NameOf[T]()).Msg("can't initialize service")
	}
}

var (
	ErrUnexpectedPrivateKeyType = errors.New("provided private key is not ECDSA")
	ErrInvalidPrivateKey        = errors.New("private key is invalid")
)

func decodeECDSA(pemEncoded string) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(pemEncoded))
	if block == nil || len(block.Bytes) == 0 {
		return nil, ErrInvalidPrivateKey
	}

	privateKey, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("failed to parse private key: %w", err)
	}

	parsedKey, parsed := privateKey.(*ecdsa.PrivateKey)
	if !parsed {
		return nil, ErrUnexpectedPrivateKeyType
	}

	return parsedKey, nil
}
