// Package httpd implements the HTTP file server: browsing and downloading with
// GET, uploading with PUT, removing with DELETE, creating a folder with MKCOL
// and renaming with MOVE, with Basic and Digest authentication for programs
// and a login page with session cookies for browsers.
//
// It is a port of an Express server, so the reply shapes and the authentication
// rules are the ones that server produced. The browsable listing is not: it is
// this server's own page, and the assets it needs are inlined into it so that
// every URL stays a path in the served folder. The legacy
// dls_directory_reader endpoint still answers exactly what it always did. The
// package is named httpd rather than http so that it can import net/http.
package httpd

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mailsvb/go-fs/internal/admin"
	"github.com/mailsvb/go-fs/internal/config"
	"github.com/mailsvb/go-fs/internal/httpd/viewer"
	"github.com/mailsvb/go-fs/internal/logging"
	"github.com/mailsvb/go-fs/internal/mp3edit"
	"github.com/mailsvb/go-fs/internal/service"
	"github.com/mailsvb/go-fs/internal/store"
	"github.com/mailsvb/go-fs/internal/tlsconf"
	"github.com/mailsvb/go-fs/internal/vfs"
)

// readerPath is the legacy listing endpoint one client asks for by name.
var readerPath = regexp.MustCompile(`/dls_directory_reader\.(php|asp)$`)

// The WebDAV verbs this server answers, which net/http has no constants for.
// They are used rather than an endpoint of their own because every URL here is
// a path in the served folder: a /api/ prefix would shadow a real name.
const (
	methodMkcol = "MKCOL"
	methodMove  = "MOVE"
	// the rest are WebDAV's own, answered while http.services.webdav is on; see
	// webdav.go
	methodPropfind  = "PROPFIND"
	methodProppatch = "PROPPATCH"
	methodLock      = "LOCK"
	methodUnlock    = "UNLOCK"
	methodCopy      = "COPY"
)

// Server serves the file tree over HTTP, over TLS, or over both.
type Server struct {
	// snapshot holds what a reload may swap. Every request takes one snapshot
	// at the top of ServeHTTP and is served entirely by it.
	snapshot atomic.Pointer[settings]
	root     *vfs.Root
	log      *slog.Logger
	// requests numbers the requests, for the req of their records
	requests atomic.Uint64

	// tokens signs and reads the session tokens a logged in browser carries.
	tokens *signer
	// nonceKey signs the digest nonces this server hands out, so that a nonce
	// carries its own age and needs nothing to be remembered about it.
	nonceKey []byte
	// shareFallback signs the share links while http.main.shareLinkSecret is
	// empty, which it only is when the file could not be given one; see
	// shareSecret in share.go.
	shareFallback []byte
	// keys keeps what the server generates for itself, the keys above and
	// the certificate of https, across a restart; nil keeps nothing.
	keys *store.Bucket
	// logins counts the wrong passwords each client address has sent, and
	// locks the ones that sent too many.
	logins *loginTracker
	// admin is the interface that edits the configuration file, served under
	// the go-fs marker to a session of an account that sets isAdmin. It is nil
	// when there is no file to edit, which is what a test builds.
	admin *admin.Handler
	// updater takes a new binary at ?go-fs=update. It is nil unless main
	// handed one over, and a test that is not about updates leaves it so.
	updater Updater
	// configPath is the configuration file, which a password change is
	// written to; "" where there is none, and then nobody may change one.
	configPath string
	// reloader applies the configuration file to every running server at
	// once, which a password change calls after writing it; see SetReloader.
	reloader func() error
	// passwordMu keeps two password changes from rewriting the file at once.
	passwordMu sync.Mutex

	plain  net.Listener
	secure net.Listener
	server *http.Server

	wg sync.WaitGroup
	// done is closed by Shutdown, so that what runs on its own — the retention
	// sweep — stops for a shutdown that was asked for directly rather than by
	// cancelling the context Start was given.
	done chan struct{}
	// sweepMu keeps two sweeps of the same folder from interleaving: the one
	// runCleanup starts right away may still be running when another is
	// called directly, and a file one of them removes is reported before the
	// other one looks.
	sweepMu sync.Mutex

	mu       sync.Mutex
	shutdown bool

	// uploadLocks serializes the finishing chunk of a chunked upload per
	// target path; see uploadLock in handlers.go.
	uploadLocks sync.Map
	// registryMu is held shared by everything that adds to the registry and
	// exclusively by its garbage collection, so a blob cannot be collected
	// between being found unreferenced and being linked by a push.
	registryMu sync.RWMutex
	// registryRepositoryLocks serialize the changes to one repository and
	// registryUploadLocks those to one upload; see registryLock in
	// registry.go.
	registryRepositoryLocks [64]sync.Mutex
	registryUploadLocks     [64]sync.Mutex
	// registrySummaries are the images the registry page has read; see
	// summarize in registry_page.go.
	registrySummaries summaryCache
	// registryJobs are the pulls from and pushes to other registries the
	// registry page started; see registry_jobs.go.
	registryJobs registryJobs
	// transferEvents are the listings that are told when a transfer of their
	// account starts or ends; see events.go.
	transferEvents transferEvents
	// dav holds the locks of the WebDAV clients; see webdav.go.
	dav davState
	// jellyfin keeps what the Jellyfin clients played; see jellyfin.go.
	jellyfin jellyfinState
	// subsonic keeps what the OpenSubsonic clients played; see subsonic.go.
	subsonic *subsonicState
	// sonos keeps the speakers found last; see sonos.go.
	sonos sonosState
}

// New prepares a server. The base folder has to exist and every configured
// regular expression has to compile, so that a typo is reported at startup
// rather than at the first request that would have matched.
// settings is the part of the server a reload can replace: the section and
// everything compiled from it.
type settings struct {
	cfg      config.HTTP
	https    config.HTTPS
	accounts []*account
	// tokens are the [[tokens]] entries, resolved as accounts of their own.
	// They are kept apart from accounts, so that nothing that looks an
	// account up by name — a session, the login form — can reach one.
	tokens []*account
	// s3accounts are the [[users]] entries that set s3, which sign their
	// requests to the S3 API. An entry that sets s3 and not http is only
	// here, so it can neither log in through the browser nor send Basic.
	s3accounts []*account
	// registryAccounts are the [[users]] entries that set registry, which
	// push to the container registry with Basic credentials. Like s3accounts
	// they are a list of their own, so a registry-only entry cannot reach the
	// file tree.
	registryAccounts []*account
	// profileAccounts are the [[users]] entries that have a password, whatever
	// servers they set: each may log in to the Profile page and change its
	// password there, and a session of one that sets neither http nor
	// registry reaches nothing else.
	profileAccounts []*account
	// registry is the store under general.baseFolderRegistry, nil when the
	// registry is off.
	registry *registryStore
	// jellyfin says that there is a jellyfin repository, while which the
	// server answers Jellyfin clients, and subsonic that there is a
	// subsonic repository, while which it answers OpenSubsonic clients.
	jellyfin bool
	subsonic bool
	// publicPaths are http.connection.pathsWithoutAuth compiled: the paths a GET or a
	// HEAD may read without an account. Every other path needs one.
	publicPaths []*regexp.Regexp
	// musicPaths are the folders of the jellyfin and the subsonic
	// repositories, which need an account even where one of publicPaths
	// matches them.
	musicPaths []*regexp.Regexp
	// proxies are http.main.trustedProxies compiled, the addresses whose
	// X-Forwarded-For and X-Forwarded-Proto are believed.
	proxies []netip.Prefix
	// ssh is [general.ssh], the algorithms a send to another host may use.
	ssh config.SSH
	// servers are the [[servers]] entries, the hosts a send may name.
	servers []config.Server
	// disks is the folder of the Disks page, nil while it is off.
	disks diskFolder
	// registryTrusts are [[http.registry.trust]], read, and
	// verifications what checking signatures against them came to.
	registryTrusts []registryTrust
	verifications  *verificationCache
	// imageSigns are [[http.registry.imagesign]], read, and
	// imageSignChecks what checking images against them came to.
	imageSigns      []imageSign
	imageSignChecks *imageSignCache
}

func (s *Server) settings() *settings {
	return s.snapshot.Load()
}

// newSettings compiles a section into what the request path needs. users are
// the [[users]] entries, all of them: those that set http, s3 or registry are
// accounts of those, and every one with a password may change it. root is the served folder: where it ignores case the path
// patterns have to as well, and it is the folder a token without its own is
// served.
func newSettings(cfg config.HTTP, https config.HTTPS, sshCfg config.SSH, users []config.User, tokens []config.Token, servers []config.Server, root *vfs.Root, logger *slog.Logger) (*settings, error) {
	fold := root.CaseInsensitive()
	var web, s3, registry, profile []config.User
	for _, user := range users {
		// every entry with a password may log in to change it, an FTP or an
		// SFTP account too, and reaches nothing else that way
		if user.Password != "" {
			profile = append(profile, user)
		}
		// an entry that sets s3 or registry alone is an account of that API
		// and nothing else
		if user.HTTP {
			web = append(web, user)
		}
		if user.S3 {
			s3 = append(s3, user)
		}
		if user.Registry {
			registry = append(registry, user)
		}
	}
	accounts, err := buildAccounts(web, fold)
	if err != nil {
		return nil, err
	}
	profileAccounts, err := buildAccounts(profile, fold)
	if err != nil {
		return nil, err
	}
	s3accounts, err := buildAccounts(s3, fold)
	if err != nil {
		return nil, err
	}
	registryAccounts, err := buildAccounts(registry, fold)
	if err != nil {
		return nil, err
	}
	var store *registryStore
	if cfg.RegistryBaseFolder != "" {
		store, err = newRegistryStore(cfg.RegistryBaseFolder, logger)
		if err != nil {
			return nil, fmt.Errorf("general.baseFolderRegistry: %w", err)
		}
	}
	bearers, err := buildTokens(tokens, fold)
	if err != nil {
		return nil, err
	}
	public := make([]*regexp.Regexp, 0, len(cfg.PathsWithoutAuth))
	for i, pattern := range cfg.PathsWithoutAuth {
		compiled, err := compilePattern(pattern, fold)
		if err != nil {
			return nil, fmt.Errorf("http.connection.pathsWithoutAuth[%d]: %w", i, err)
		}
		public = append(public, compiled)
	}
	// a music library is read by its listeners, who log in to it from their
	// clients, and nobody else: its folder needs an account even where
	// pathsWithoutAuth would open it
	musicFolders := slices.Concat(cfg.JellyfinFolders, cfg.SubsonicFolders)
	musicPaths := make([]*regexp.Regexp, 0, len(musicFolders))
	for _, folder := range musicFolders {
		compiled, err := compilePattern("^"+regexp.QuoteMeta(folder)+"(/|$)", fold)
		if err != nil {
			return nil, err
		}
		musicPaths = append(musicPaths, compiled)
	}
	proxies := make([]netip.Prefix, 0, len(cfg.TrustedProxies))
	for i, entry := range cfg.TrustedProxies {
		prefix, err := config.ParseProxy(entry)
		if err != nil {
			return nil, fmt.Errorf("http.main.trustedProxies[%d]: %w", i, err)
		}
		proxies = append(proxies, prefix)
	}
	disks, err := openDisks(cfg.DisksFolder, logger)
	if err != nil {
		return nil, fmt.Errorf("general.baseFolderDisks: %w", err)
	}
	trusts, err := loadRegistryTrusts(cfg.RegistryTrust)
	if err != nil {
		return nil, err
	}
	signs, err := loadImageSigns(cfg.ImageSign)
	if err != nil {
		return nil, err
	}
	return &settings{cfg: cfg, https: https, accounts: accounts, tokens: bearers,
		s3accounts: s3accounts, registryAccounts: registryAccounts, profileAccounts: profileAccounts, registry: store,
		jellyfin: len(cfg.JellyfinFolders) > 0, subsonic: len(cfg.SubsonicFolders) > 0, publicPaths: public,
		musicPaths: musicPaths, proxies: proxies, ssh: sshCfg, servers: servers,
		disks: disks, registryTrusts: trusts, verifications: &verificationCache{},
		imageSigns: signs, imageSignChecks: &imageSignCache{}}, nil
}

// Reload swaps the accounts, the tokens, the paths and the limits that are read
// per request. The ports, the folder, the certificate and the settings baked into
// the http.Server and its listener at Start report ErrNeedsRestart.
func (s *Server) Reload(cfg config.HTTP, https config.HTTPS, sshCfg config.SSH, users []config.User, tokens []config.Token, servers []config.Server) error {
	current := s.settings()
	if cfg.Enabled != current.cfg.Enabled || cfg.Port != current.cfg.Port ||
		cfg.Address != current.cfg.Address ||
		cfg.Basefolder != current.cfg.Basefolder ||
		cfg.MaxConnections != current.cfg.MaxConnections ||
		cfg.SessionTokenSecret != current.cfg.SessionTokenSecret ||
		cfg.ReadTimeout != current.cfg.ReadTimeout ||
		cfg.WriteTimeout != current.cfg.WriteTimeout ||
		cfg.IdleTimeout != current.cfg.IdleTimeout ||
		https.Enabled != current.https.Enabled || https.Port != current.https.Port ||
		https.Cert != current.https.Cert || https.Key != current.https.Key {
		return service.ErrNeedsRestart
	}
	next, err := newSettings(cfg, https, sshCfg, users, tokens, servers, s.root, s.log)
	if err != nil {
		// a broken account or pattern leaves the running one in place
		return err
	}
	s.warnAboutNoReader(next)
	s.warnAboutTheRegistry(next)
	s.warnAboutJellyfin(next)
	s.warnAboutSubsonic(next)
	// the token lifetime needs nothing done to it: it is read from the
	// snapshot when a token is minted, so a reload changes what is issued from
	// here on and leaves a live token with the expiry it was signed with. The
	// login lock is the same: its two settings are read at every failure, and
	// an address that is locked stays locked for as long as it was told
	s.snapshot.Store(next)
	s.discoverJellyfin(next)
	return nil
}

// New prepares a server. sshCfg is [general.ssh], which sending a file to
// another host goes by. bearers are the bearer tokens, which only this server
// reads. servers are the hosts a send may name. configPath is the file the
// admin interface edits; empty leaves the interface out. keys is where the
// keys and the certificate the server generates for itself are kept, so that
// they stay the same across a restart; nil keeps them for this run only.
// data is the persistent data file, where what Jellyfin clients played is
// kept; nil keeps it for this run only.
func New(cfg config.HTTP, https config.HTTPS, sshCfg config.SSH, users []config.User, bearers []config.Token, servers []config.Server, configPath string, keys *store.Bucket, data *store.Store, logger *slog.Logger) (*Server, error) {
	root, err := vfs.New(cfg.Basefolder)
	if err != nil {
		return nil, fmt.Errorf("general.baseFolderFiles: %w", err)
	}

	set, err := newSettings(cfg, https, sshCfg, users, bearers, servers, root, logger)
	if err != nil {
		return nil, err
	}

	// measured MP3s are kept, so that a file is decoded once for as long as
	// it stays as it is, across restarts too
	var measured mp3edit.Bucket
	if data != nil {
		measured = data.Bucket("mp3gain")
	}
	mp3edit.Persist(measured, logger)

	// kept, so that a digest client is not refused the nonce it was handed
	// before a restart
	nonceKey, _, err := keptKey(keys, "http.digestNonce", 32, logger)
	if err != nil {
		return nil, err
	}
	// kept only when it is used, which it is while there is no configured
	// secret
	shareFallback := make([]byte, 64)
	if cfg.ShareLinkSecret == "" {
		shareFallback, _, err = keptKey(keys, "http.shareLink", 64, logger)
	} else {
		_, err = rand.Read(shareFallback)
	}
	if err != nil {
		return nil, err
	}

	tokens, err := newSigner(cfg.SessionTokenSecret, keys, logger)
	if err != nil {
		return nil, err
	}

	server := &Server{
		root:          root,
		log:           logger,
		tokens:        tokens,
		nonceKey:      nonceKey,
		shareFallback: shareFallback,
		keys:          keys,
		logins:        newLoginTracker(),
		done:          make(chan struct{}),
		dav:           newDAVState(),
		jellyfin:      newJellyfinState(data, logger),
		subsonic:      newSubsonicState(data, logger),
		configPath:    configPath,
	}
	if configPath != "" {
		// built whether or not the switch is on: the switch is read from the
		// snapshot on every request, so a reload can flip it without a restart
		server.admin, err = admin.New(configPath, logger)
		if err != nil {
			return nil, err
		}
	}
	server.snapshot.Store(set)
	server.server = &http.Server{
		Handler:      server,
		ReadTimeout:  seconds(cfg.ReadTimeout),
		WriteTimeout: seconds(cfg.WriteTimeout),
		IdleTimeout:  seconds(cfg.IdleTimeout),
		// the headers are bounded even where the body is not, so a connection
		// that dribbles a request line forever does not hold a slot
		ReadHeaderTimeout: headerTimeout,
		// what net/http reports on its own: a handler that panicked lands at
		// error, a client that failed its TLS handshake in the trace
		ErrorLog: logging.HTTPErrorLog(logger, "http"),
		// each connection is recorded as it comes and goes, so a client that
		// "cannot connect" can be told apart from one whose request failed
		ConnState: server.connState,
	}
	return server, nil
}

// logFor is the logger of a request: the server's, with the number of the
// request, so that every record a handler writes ties up with the request's
// "http <" and "http >".
func (s *Server) logFor(r *http.Request) *slog.Logger {
	return logging.From(r.Context(), s.log)
}

// connState is the http.Server's report of a connection's life. Only the
// ends of it are recorded: the states in between are per request, and the
// request has a record of its own.
func (s *Server) connState(conn net.Conn, state http.ConnState) {
	switch state {
	case http.StateNew:
		s.log.Debug("http connection established", "client", conn.RemoteAddr().String(),
			"local", conn.LocalAddr().String())
	case http.StateClosed, http.StateHijacked:
		s.log.Debug("http connection closed", "client", conn.RemoteAddr().String())
	}
}

// Start binds the listeners and serves until ctx is cancelled. The two
// listeners are independent: http.main.enabled serves the plain port, https.enabled
// the TLS one, and either may be on alone.
func (s *Server) Start(ctx context.Context) error {
	set := s.settings()
	if !set.cfg.Enabled && !set.https.Enabled {
		return errors.New("neither http nor https is enabled")
	}

	if set.cfg.Enabled {
		plain, err := net.Listen("tcp",
			net.JoinHostPort(set.cfg.Address, strconv.Itoa(set.cfg.Port)))
		if err != nil {
			return err
		}
		s.plain = limited(plain, set.cfg.MaxConnections)
		s.log.Info("http listening", "protocol", "http",
			"address", listenAddress(plain), "port", listenPort(plain))
	}

	if set.https.Enabled {
		tlsConfig, err := tlsconf.Build(set.https.Cert, set.https.Key, "https.cert", "https.key", s.keys, s.log)
		if err != nil {
			s.closeListeners()
			return err
		}
		raw, err := net.Listen("tcp",
			net.JoinHostPort(set.cfg.Address, strconv.Itoa(set.https.Port)))
		if err != nil {
			s.closeListeners()
			return err
		}
		// the connection limit goes underneath the TLS listener: net/http
		// recognises a connection as TLS by its type, so a wrapper around the
		// *tls.Conn would leave Request.TLS empty
		secure := tls.NewListener(limited(raw, set.cfg.MaxConnections), tlsConfig)
		s.secure = secure
		s.log.Info("http listening", "protocol", "https",
			"address", listenAddress(secure), "port", listenPort(secure))
	}

	s.warnAboutTheAdminInterface(set)
	s.warnAboutNoReader(set)
	s.warnAboutTheRegistry(set)
	s.warnAboutJellyfin(set)
	s.warnAboutSubsonic(set)
	s.discoverJellyfin(set)

	go func() {
		<-ctx.Done()
		_ = s.Shutdown(context.Background())
	}()

	for _, listener := range []net.Listener{s.plain, s.secure} {
		if listener == nil {
			continue
		}
		s.wg.Add(1)
		go func(listener net.Listener) {
			defer s.wg.Done()
			if err := s.server.Serve(listener); err != nil &&
				!errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
				s.log.Error("http serve failed", "error", err)
			}
		}(listener)
	}

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runCleanup(ctx)
	}()
	// the speakers are searched for in the background, so that no request
	// waits for a search; see sonos_discovery.go
	if sonosInBackground {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.runSonosDiscovery(ctx)
		}()
	}
	return nil
}

// warnAboutNoReader says that the file tree cannot be read by anyone: every
// path needs an account unless http.connection.pathsWithoutAuth lists it, and there is
// neither an account nor a token. Shares and the pages that decide for
// themselves still work, which is why it is not refused.
func (s *Server) warnAboutNoReader(set *settings) {
	if len(set.accounts) == 0 && len(set.tokens) == 0 && len(set.publicPaths) == 0 {
		s.log.Warn("no [[users]] entry sets http, there is no bearer token and http.connection.pathsWithoutAuth is empty, " +
			"so nobody can read the files over http")
	}
}

// warnAboutTheAdminInterface says, at the moment the listeners are bound, what
// is worth knowing about the interface that edits the configuration file: that
// it is on but nobody can reach it, and that it is reachable over plain HTTP
// from beyond this host, where the admin session and every password on the
// page cross the network in the clear. Neither is refused: the first is how a
// fresh file starts out, and the second is what a proxy that terminates TLS in
// front of this server looks like.
func (s *Server) warnAboutTheAdminInterface(set *settings) {
	if s.admin == nil || !set.cfg.EnableAdminInterface {
		return
	}
	admins := 0
	for _, user := range set.accounts {
		if user.isAdmin {
			admins++
		}
	}
	if admins == 0 {
		s.log.Warn("http.main.enableAdminInterface is on but no account sets isAdmin, " +
			"so nobody can reach the admin interface")
	}
	if set.cfg.Enabled && !isLoopback(set.cfg.Address) {
		s.log.Warn("the admin interface is reachable over plain http on an address that is "+
			"not the loopback one, so the admin session and every password on its page "+
			"cross the network in the clear unless a proxy terminates TLS in front of it; "+
			"serve it over https instead", "address", set.cfg.Address, "port", set.cfg.Port)
	}
}

// isLoopback reports an address that only the host itself can reach. An empty
// address binds every interface, so it is not one.
func isLoopback(address string) bool {
	if address == "" {
		return false
	}
	parsed := net.ParseIP(address)
	return parsed != nil && parsed.IsLoopback()
}

// Addr reports the bound plain address, which is useful when port 0 was asked
// for.
func (s *Server) Addr() net.Addr {
	if s.plain == nil {
		return nil
	}
	return s.plain.Addr()
}

// SecureAddr reports the bound TLS address.
func (s *Server) SecureAddr() net.Addr {
	if s.secure == nil {
		return nil
	}
	return s.secure.Addr()
}

// Shutdown closes the listeners and drops every open connection.
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	if s.shutdown {
		s.mu.Unlock()
		return nil
	}
	s.shutdown = true
	close(s.done)
	s.mu.Unlock()

	_ = s.server.Close()
	s.closeListeners()
	s.stopJellyfinDiscovery()
	s.wg.Wait()
	return nil
}

func (s *Server) closeListeners() {
	for _, listener := range []net.Listener{s.plain, s.secure} {
		if listener != nil {
			_ = listener.Close()
		}
	}
}

// ServeHTTP resolves the path once, authenticates, authorizes and dispatches.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// one snapshot for the whole request, so a reload halfway through cannot
	// authenticate against one account list and authorize against another
	set := s.settings()
	// every record of the request carries its number, which is what ties
	// them together where one connection carries several requests at once,
	// as HTTP/2 does; client keeps the port, which ties the requests of one
	// connection together as it does for the FTP trace
	id := s.requests.Add(1)
	// only req is added to the logger the handlers take: the records of the
	// handlers name the address as "address", which honours a proxy, and a
	// Subsonic record's "client" is the app
	log := s.logFor(r).With("req", id)
	trace := log.Enabled(r.Context(), slog.LevelDebug)
	if trace {
		// the query is shown with its credentials masked: a Subsonic
		// password, a Jellyfin api_key, the key of a share link, an S3
		// signature; the header with what authenticates masked
		attrs := []slog.Attr{
			slog.String("method", r.Method),
			slog.String("url", logging.URL(r.URL)),
			slog.String("client", r.RemoteAddr),
			slog.String("host", r.Host),
			slog.String("proto", r.Proto),
			slog.Any("header", logging.Headers(r.Header)),
			slog.Int64("contentLength", r.ContentLength),
		}
		if r.TLS != nil {
			attrs = append(attrs, slog.Any("tls", logging.TLS(r.TLS)))
		}
		log.LogAttrs(r.Context(), slog.LevelDebug, "http <", attrs...)
	}
	r = r.WithContext(logging.WithLogger(r.Context(), log))

	// the answer is recorded when it is complete, with what the handler
	// decided and how long it took: one line per request, which is what the
	// question "what happened at 14:32" is answered from
	recorder := &responseRecorder{ResponseWriter: w, status: http.StatusOK, trace: trace}
	var body *countingBody
	if trace && r.Body != nil && r.Body != http.NoBody {
		body = &countingBody{ReadCloser: r.Body}
		r.Body = body
	}
	started := time.Now()
	defer func() {
		if !trace {
			return
		}
		attrs := []slog.Attr{
			slog.String("method", r.Method),
			slog.String("url", r.URL.Path),
			slog.String("client", r.RemoteAddr),
			slog.Int("status", recorder.status),
			slog.Int64("bytes", recorder.bytes),
			slog.Duration("took", time.Since(started).Round(time.Millisecond)),
		}
		if recorder.header != nil {
			attrs = append(attrs, slog.Any("header", logging.Headers(recorder.header)))
		}
		if body != nil {
			attrs = append(attrs, slog.Int64("bodyRead", body.n))
		}
		log.LogAttrs(r.Context(), slog.LevelDebug, "http >", attrs...)
	}()
	w = recorder

	// a request signed for S3 is an S3 request, whatever its path: the path
	// names a bucket and a key there, and a trailing slash is part of the key,
	// so it is not resolved the way a path of the file tree is
	if isS3Request(r) {
		s.handleS3(set, w, r)
		return
	}

	// a Jellyfin client says so in every request it sends with its token, and
	// in the few it sends before it has one; its paths name items of the
	// music libraries rather than files
	if set.jellyfin && isJellyfinRequest(r) {
		s.serveJellyfin(set, w, r)
		return
	}

	// an OpenSubsonic client asks for the methods of the API below /rest,
	// whose paths name no files
	if set.subsonic && isSubsonicRequest(r) {
		s.serveSubsonic(set, w, r)
		return
	}

	// the Trash page shows the paths of the trash rather than of the served
	// folder, and decides for itself who may be there
	if action := trashPageAction(r); action != "" {
		s.handleTrash(set, w, r, action)
		return
	}

	// so does the Disks page, whose disks are no files of the served folder
	if action := disksPageAction(r); action != "" {
		s.handleDisks(set, w, r, action)
		return
	}

	// and the Radio page, which keeps the stations of the radio
	// repositories whether or not the files are served
	if action := radioPageAction(r); action != "" {
		s.handleRadio(set, w, r, action)
		return
	}

	// and the Profile page and the password change, which any account with
	// a password may reach, whatever else it may
	if action := profileAction(r); action != "" {
		s.handleProfile(set, w, r, action)
		return
	}

	// the container registry owns /v2 while it is on: its paths name
	// repositories, blobs and manifests rather than files, so they are not
	// resolved against the served folder
	if set.registry != nil && isRegistryPath(r.URL.Path) {
		s.handleRegistry(set, w, r)
		return
	}

	// the go-fs card of Home Assistant and its API are below /.go-fs/ha/,
	// and decide for themselves who may use them: the card is code anyone
	// may load, the API takes a bearer token that sets allowHomeAssistant
	if s.haPath(r.URL.Path) {
		s.handleHomeAssistant(set, w, r)
		return
	}

	// /.go-fs/ is go-fs's own and never a folder of the served tree (see
	// vfs.ReservedName): the document viewer is served below it, to anyone,
	// since it holds nothing but the code of the page, and every other path
	// in it is not there
	if s.reservedPath(r.URL.Path) {
		if strings.HasPrefix(r.URL.Path, viewer.Root) {
			viewer.Serve(w, r)
			return
		}
		http.NotFound(w, r)
		return
	}

	target := s.root.Resolve("/", r.URL.Path)
	if !target.Valid {
		// a path that leaves the served folder is answered as a path that is
		// not there, which is what it is from the client's side
		s.logFor(r).Debug("http path refused", "url", r.URL.Path)
		http.NotFound(w, r)
		return
	}

	// the login endpoints come before authentication: the login page for a
	// folder that needs an account has to be reachable without one, and POST
	// is protected by default
	if action := sessionAction(r); action != "" {
		s.handleSession(set, w, r, target, action)
		return
	}
	// so does the admin interface, which decides for itself who may be here
	if admin.IsAction(r.URL.Query().Get(sessionParam)) {
		s.handleAdmin(set, w, r)
		return
	}
	// and so does the update endpoint
	if r.URL.Query().Get(sessionParam) == actionUpdate {
		s.handleUpdate(set, w, r)
		return
	}
	// and so does the registry page, which lets in whoever may pull
	if action := registryPageAction(r); action != "" {
		s.handleRegistryPage(set, w, r, target, action)
		return
	}

	// everything below serves the files of the served folder, which may be
	// switched off: / then offers the pages that are left, and every other
	// path is not there
	if !filesOn(set) {
		s.withoutFiles(set, w, r)
		return
	}

	// a share link stands in for an account, for the download of the one
	// file it was made for and nothing else
	if s.sharedFile(set, r, target) {
		s.logFor(r).Info("http share link used", "file", target.Virtual,
			"address", clientAddress(set, r))
		s.handleGet(set, w, r, target, credential{method: "share"})
		return
	}
	// and so does the link a Sonos speaker was told to play a file by
	if s.sonosFile(set, r, target) {
		s.logFor(r).Debug("http sonos link used", "file", target.Virtual,
			"address", clientAddress(set, r))
		s.handleGet(set, w, r, target, credential{method: "sonos"})
		return
	}

	method := r.Method
	if dlsReader(w, r) {
		// the DLS scanner signs its reader requests in the body rather than
		// with a header; they list a folder, so they need what browsing it
		// with GET needs, and a protected folder still needs an account
		method = http.MethodGet
		s.logFor(r).Debug("http directory reader with the DLS credentials", "path", target.Virtual,
			"address", clientAddress(set, r))
	}
	cred, ok := s.authenticate(set, w, r, method, target.Virtual)
	if !ok {
		return
	}
	// fetching a URL into a folder decides who may for itself, once it
	// knows who is asking: a session, which no public method stands in for
	if action := fetchAction(r); action != "" {
		s.handleFetch(set, w, r, target, cred, action)
		return
	}
	// and so does sending a file to another host
	if action := sendAction(r); action != "" {
		s.handleSend(set, w, r, target, cred, action)
		return
	}
	// and so does fetching a file of a stored server into the served tree,
	// with the listing of its folders that the dialog chooses from
	if action := remoteFetchAction(r); action != "" {
		s.handleRemoteFetch(set, w, r, cred, action)
		return
	}
	// and so does the stream that tells a listing about its transfers
	if eventsAction(r) {
		s.handleEvents(w, r, cred)
		return
	}
	// and so does the MP3 tag editor of the listing
	if mp3tagsAction(r) {
		s.handleMP3Tags(set, w, r, target, cred)
		return
	}
	// and so does playing a file on a Sonos speaker
	if sonosAction(r) {
		s.handleSonos(set, w, r, target, cred)
		return
	}
	// and so does browsing a stored server
	if remoteAction(r) {
		s.handleRemote(set, w, r, cred)
		return
	}
	user := cred.user
	// a WebDAV client, or a method only WebDAV has, is answered by WebDAV,
	// which checks what the account may do path by path
	if davRequest(set, r) {
		s.serveDAV(set, w, r, target, user)
		return
	}
	act := actionOf(r.Method, target)
	if !s.permits(set, user, method, target.Virtual, act) {
		s.logFor(r).Debug("http request not allowed for the account",
			"user", nameOf(user), "method", r.Method, "action", act, "path", target.Virtual)
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	// a file a WebDAV client has locked is not changed under it
	switch r.Method {
	case http.MethodPut, http.MethodDelete, methodMkcol, methodMove:
		release, ok := s.davHold(set, w, target.Virtual)
		if !ok {
			return
		}
		defer release()
	}

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleGet(set, w, r, target, cred)
	case http.MethodPut:
		if !s.sameSite(set, w, r) {
			return
		}
		s.handlePut(set, w, r, target, user, act == actOverwrite)
	case http.MethodDelete:
		if !s.sameSite(set, w, r) {
			return
		}
		s.handleDelete(set, w, r, target, user)
	case methodMkcol:
		if !s.sameSite(set, w, r) {
			return
		}
		s.handleMkcol(set, w, r, target, user)
	case methodMove:
		if !s.sameSite(set, w, r) {
			return
		}
		s.handleMove(set, w, r, target, user)
	case http.MethodPost:
		if !readerPath.MatchString(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		s.handleDirectoryReader(set, w, r, target, user)
	default:
		s.logFor(r).Debug("http method not allowed", "method", r.Method, "url", r.URL.Path)
		w.Header().Set("Allow", "GET, HEAD, PUT, DELETE, POST, MKCOL, MOVE")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
	}
}

// responseRecorder remembers the status and the size of an answer for its
// record. Unwrap hands the real writer to http.ResponseController, so that a
// handler that needs to flush or set a deadline still can.
type responseRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
	wrote  bool
	// trace keeps the header as it was sent, for the record of the answer
	trace  bool
	header http.Header
}

func (r *responseRecorder) WriteHeader(status int) {
	if !r.wrote {
		r.status = status
		r.wrote = true
		r.keepHeader()
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	if !r.wrote {
		r.keepHeader()
	}
	r.wrote = true
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

func (r *responseRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// keepHeader copies the header the moment it goes out, since a handler may
// change the map afterwards to no effect.
func (r *responseRecorder) keepHeader() {
	if r.trace {
		r.header = r.ResponseWriter.Header().Clone()
	}
}

// countingBody counts what a handler read of a request's body, which can be
// less than the client sent: a refused upload is answered unread.
type countingBody struct {
	io.ReadCloser
	n int64
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.n += int64(n)
	return n, err
}

// headerTimeout is how long the request line and the headers may take. The
// body has its own limit in readTimeout, which is off for uploads that take
// longer than that; this one is not, because no client needs a minute to send
// its headers.
const headerTimeout = 30 * time.Second

// limited caps how many connections a listener hands out at once.
func limited(listener net.Listener, max int) net.Listener {
	if max < 1 {
		return listener
	}
	return &limitedListener{Listener: listener, slots: make(chan struct{}, max)}
}

type limitedListener struct {
	net.Listener
	slots chan struct{}
}

func (l *limitedListener) Accept() (net.Conn, error) {
	l.slots <- struct{}{}
	conn, err := l.Listener.Accept()
	if err != nil {
		<-l.slots
		return nil, err
	}
	return &limitedConn{Conn: conn, release: func() { <-l.slots }}, nil
}

type limitedConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}

func seconds(value int) time.Duration {
	if value <= 0 {
		return 0
	}
	return time.Duration(value) * time.Second
}

func listenAddress(listener net.Listener) string {
	if tcp, ok := listener.Addr().(*net.TCPAddr); ok {
		return tcp.IP.String()
	}
	return listener.Addr().String()
}

func listenPort(listener net.Listener) int {
	if tcp, ok := listener.Addr().(*net.TCPAddr); ok {
		return tcp.Port
	}
	return 0
}

// nameOf is the account a request was answered for, for the transfer records. A
// public request has none, which is what the dash says.
func nameOf(user *account) string {
	if user == nil {
		return "-"
	}
	return user.name
}

// addressOf is the address the connection came from, without its port. It is
// what the connection records use; everything that says who a request is from
// uses clientAddress, which looks through a trusted proxy.
func addressOf(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// reservedPath reports whether a request path is in the folder at the top of
// the served tree that go-fs keeps for itself, spelled in whatever case the
// filesystem would take for it.
func (s *Server) reservedPath(requestPath string) bool {
	virtual, _ := vfs.Normalize("/", requestPath)
	first, _, _ := strings.Cut(strings.TrimPrefix(virtual, "/"), "/")
	if s.root.CaseInsensitive() {
		return strings.EqualFold(first, vfs.ReservedName)
	}
	return first == vfs.ReservedName
}
