// Command shoplannerctl is the command-line client of the shoplanner HTTP API.
//
// Almost all of it is an embedded restish: every operation in openapi3.gen.json becomes a root command
// (`shoplannerctl product-list-get`), authenticated by the ctlauth handler, which logs in on first use and
// keeps the tokens in restish's token cache. Two commands restish cannot provide are handled here before
// restish sees the arguments: `watch` (the list events WebSocket) and `logout` (drop the cached tokens).
//
// The server is SHOPLANNER_URL, default http://localhost:3000/api/v1; a URL without a path, such as
// http://localhost:3000, gets the spec's /api/v1 appended (shoplannerctl.ResolveBaseURL).
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"syscall"

	restish "github.com/rest-sh/restish/v2"
	"github.com/rest-sh/restish/v2/auth"
	"github.com/rest-sh/restish/v2/config"
	"github.com/spf13/cobra"

	"go-backend/internal/shoplannerctl"
	"go-backend/internal/shoplannerctl/ctlauth"
)

const (
	commandName = "shoplannerctl"
	apiName     = "shoplanner"
	profileName = "default"
	// securityScheme is the name of the scheme in openapi3.gen.json that authenticated operations require.
	securityScheme = "ApiKeyAuth"

	baseURLUsage = "server URL; /api/v1 is appended when it has no path"

	shortRevision = 7
	stateDirPerm  = 0o700

	commandShort = "Command-line client for the shoplanner API"
	commandLong  = `Command-line client for the shoplanner API.

Every API operation is a command: run "shoplannerctl product-list-get" or "shoplannerctl auth-login --help".
Authenticated commands ask for login and password on first use and cache the tokens, never the password.

The server is taken from SHOPLANNER_URL (default ` + shoplannerctl.DefaultBaseURL + `); /api/v1 is
appended when the URL has no path, so http://localhost:3000 works too.

Two more commands are not generated from the API:
  shoplannerctl watch <list-id>   stream the change events of a product list, one JSON object per line
  shoplannerctl logout            forget the cached tokens for the server`
)

func main() {
	os.Exit(run(os.Args))
}

// run is separate from main so deferred calls run before os.Exit.
func run(args []string) int {
	setDefaultDirs()

	if len(args) > 1 && (args[1] == "watch" || args[1] == "logout") {
		return runLocal(args[1:])
	}

	return runRestish(args)
}

// setDefaultDirs keeps shoplannerctl's restish config, token cache and spec cache apart from a personal
// restish install, unless the user points RSH_CONFIG_DIR / RSH_CACHE_DIR somewhere explicitly.
func setDefaultDirs() {
	defaults := []struct {
		env  string
		base func() (string, error)
	}{
		{env: "RSH_CONFIG_DIR", base: os.UserConfigDir},
		{env: "RSH_CACHE_DIR", base: os.UserCacheDir},
	}

	for _, d := range defaults {
		if os.Getenv(d.env) != "" {
			continue
		}

		// When the user directory is unknown restish falls back on its own and reports why.
		if base, err := d.base(); err == nil && base != "" {
			_ = os.Setenv(d.env, filepath.Join(base, commandName))
		}
	}
}

func runRestish(args []string) int {
	baseURL, err := apiRoot(shoplannerctl.BaseURL())
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)

		return 1
	}

	specPath, err := shoplannerctl.MaterializeSpec(config.NewPaths().Cache(), spec)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)

		return 1
	}

	cli := restish.New()
	cli.SetCommandName(commandName)
	cli.SetCommandDescription(commandShort, commandLong)
	cli.SetVersion(version())
	cli.AddAuthHandler(ctlauth.HandlerName, ctlauth.New())
	cli.SetDefaultConfig(defaultConfig(baseURL, specPath))
	cli.SetCommandSurface(restish.CommandSurface{
		PromotedAPI:             apiName,
		SupportCommandNamespace: "",
		HideSupportCommands:     false,
	})

	if err := cli.Run(args); err != nil {
		return reportRestishError(err)
	}

	return 0
}

// apiRoot resolves a configured server URL against the embedded spec. Every entry point goes through it, so
// restish, the auth handler, watch and logout share one API root and therefore one token cache key.
func apiRoot(raw string) (string, error) {
	root, err := shoplannerctl.ResolveBaseURL(raw, spec)
	if err != nil {
		return "", fmt.Errorf("server URL: %w", err)
	}

	return root, nil
}

// defaultConfig registers the API. BaseURL includes /api/v1 (see apiRoot): the spec's relative server
// "/api/v1" resolves against it to the same path, so restish adds nothing for it and operations append only
// their own path, while the auth handler, which gets this BaseURL, finds /auth/login under it.
//
// The handler is bound to the spec's security scheme rather than set as the profile's auth: restish applies
// profile auth to every operation that lacks an explicit `security: []`, which would make auth-login and
// user-register prompt for a login. A credential binding applies only to operations requiring the scheme.
func defaultConfig(baseURL, specPath string) *restish.Config {
	credential := &config.CredentialConfig{
		Auth:      &restish.AuthConfig{Type: ctlauth.HandlerName, Params: nil},
		AuthRef:   "",
		Satisfies: nil,
	}

	profile := &restish.ProfileConfig{
		BaseURL:         "",
		OperationBase:   "",
		Headers:         nil,
		Query:           nil,
		CACertPath:      "",
		ClientCertPath:  "",
		ClientKeyPath:   "",
		TLSSigner:       "",
		TLSSignerParams: nil,
		ServerVariables: nil,
		URLOverrides:    nil,
		Auth:            nil,
		AuthRef:         "",
		Credentials:     map[string]*config.CredentialConfig{securityScheme: credential},
	}

	api := &restish.APIConfig{
		BaseURL:                 baseURL,
		SpecURL:                 "",
		AllowCrossOriginSpec:    false,
		SpecFiles:               []string{specPath},
		OperationBase:           "",
		CommandLayout:           "",
		ServerVariables:         nil,
		URLOverrides:            nil,
		AllowedOperationOrigins: nil,
		Profiles:                map[string]*restish.ProfileConfig{profileName: profile},
		Pagination:              nil,
		RetryMaxWait:            "",
		PreserveHeaderCase:      false,
	}

	return &restish.Config{
		APIs:         map[string]*restish.APIConfig{apiName: api},
		AuthProfiles: nil,
		Cache:        config.CacheConfig{MaxSize: ""},
		Theme:        nil,
		ThemeSource:  "",
		Plugins:      nil,
		Migration:    nil,
	}
}

// reportRestishError mirrors restish's own main: an exit-code error whose Cause is nil means the response
// has already been printed and only the status should be propagated. The type lives in restish's internal
// package, so it is recognised by name and its exported Code/Cause fields.
func reportRestishError(err error) int {
	for e := err; e != nil; e = errors.Unwrap(e) {
		v := reflect.ValueOf(e)
		if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
			continue
		}

		s := v.Elem()
		code, cause := s.FieldByName("Code"), s.FieldByName("Cause")

		if s.Type().Name() != "ExitCodeError" || code.Kind() != reflect.Int || !cause.IsValid() {
			continue
		}

		if c, ok := cause.Interface().(error); ok && c != nil {
			_, _ = fmt.Fprintln(os.Stderr, c)
		}

		return int(code.Int())
	}

	_, _ = fmt.Fprintln(os.Stderr, err)

	return 1
}

func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}

	if v := info.Main.Version; v != "" && v != "(devel)" {
		return v
	}

	revision, dirty := "", false

	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}

	if revision == "" {
		return "devel"
	}

	if len(revision) > shortRevision {
		revision = revision[:shortRevision]
	}

	if dirty {
		revision += ".dirty"
	}

	return revision
}

func runLocal(args []string) int {
	root := &cobra.Command{ //nolint:exhaustruct // cobra.Command has dozens of optional fields
		Use:           commandName,
		Short:         commandShort,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(newWatchCmd(), newLogoutCmd())
	root.SetArgs(args)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := root.ExecuteContext(ctx); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)

		return 1
	}

	return 0
}

func newWatchCmd() *cobra.Command {
	var baseURL string

	cmd := &cobra.Command{ //nolint:exhaustruct // cobra.Command has dozens of optional fields
		Use:   "watch <list-id>",
		Short: "Stream the change events of a product list",
		Long: "Opens the list's event WebSocket and prints every event as one JSON object per line " +
			"until interrupted. Logs in first if no valid token is cached. Exits with an error when the " +
			"server closes the stream, e.g. because the list was deleted or the server restarted.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := apiRoot(baseURL)
			if err != nil {
				return err
			}

			return watch(cmd.Context(), root, args[0])
		},
	}
	cmd.Flags().StringVar(&baseURL, "base-url", shoplannerctl.BaseURL(), baseURLUsage)

	return cmd
}

func watch(ctx context.Context, baseURL, listID string) error {
	handler := ctlauth.New()

	ac, err := authContext(baseURL)
	if err != nil {
		return err
	}

	for attempt := 0; ; attempt++ {
		token, err := handler.Token(ctx, ac)
		if err != nil {
			return fmt.Errorf("authenticate: %w", err)
		}

		err = shoplannerctl.Watch(ctx, baseURL, listID, token, os.Stdout)

		// A cached token the server no longer accepts (its signing key changed): get a fresh one, once.
		if errors.Is(err, shoplannerctl.ErrUnauthorized) && attempt == 0 {
			ac.Force = true

			continue
		}

		return err //nolint:wrapcheck // Watch is this module's own package and already wraps its errors
	}
}

func authContext(baseURL string) (auth.AuthContext, error) {
	store, err := tokenStore()
	if err != nil {
		return auth.AuthContext{}, err
	}

	return auth.AuthContext{
		APIName:     apiName,
		ProfileName: profileName,
		BaseURL:     baseURL,
		CacheKey:    ctlauth.CacheKey(baseURL),
		Params:      map[string]string{},
		TokenStore:  store,
		Prompter:    shoplannerctl.NewStdinPrompter(os.Stdin, os.Stderr),
		Stderr:      os.Stderr,
		HTTPClient:  http.DefaultClient,
		Logger:      log.New(os.Stderr, "", 0),
		Force:       false,
	}, nil
}

// tokenStore opens the token cache restish itself uses, creating its directory: the cache's lock file
// cannot be created otherwise, and watch/logout may well run before any restish command did.
func tokenStore() (*auth.TokenCache, error) {
	path := auth.DefaultTokenCachePath()

	if err := os.MkdirAll(filepath.Dir(path), stateDirPerm); err != nil {
		return nil, fmt.Errorf("create token cache dir: %w", err)
	}

	return auth.NewTokenCache(path), nil
}

func newLogoutCmd() *cobra.Command {
	var baseURL string

	cmd := &cobra.Command{ //nolint:exhaustruct // cobra.Command has dozens of optional fields
		Use:   "logout",
		Short: "Forget the cached tokens for the server",
		Long: "Deletes the access and refresh tokens cached for the server. Tokens are stateless JWTs, so " +
			"ones already copied elsewhere stay valid until they expire.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := apiRoot(baseURL)
			if err != nil {
				return err
			}

			store, err := tokenStore()
			if err != nil {
				return err
			}

			if err := store.Delete(ctlauth.CacheKey(root)); err != nil {
				return fmt.Errorf("delete cached token: %w", err)
			}

			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "logged out of %s\n", root)

			return nil
		},
	}
	cmd.Flags().StringVar(&baseURL, "base-url", shoplannerctl.BaseURL(), baseURLUsage)

	return cmd
}
