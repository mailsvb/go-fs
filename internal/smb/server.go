// Package smb implements the SMB server: SMB 2.1 to 3.1.1 over TCP
// ([MS-SMB2]), with accounts that log in by NTLM version 2, confined to the
// served folder and governed by the same per account permissions as the FTP
// and SFTP servers.
//
// What a client connects to is a share, a folder of the served folder by a
// name of its own. An account with a base folder of its own sees that one
// alone, as a share of its name.
//
// The server grants no oplocks and no leases, so a client never works on a
// copy that someone who comes in by another protocol does not see. The named
// streams of a file, in which macOS and iOS keep its tags and the like, are
// extended attributes on disk; where the disk has none, neither has the share,
// and macOS keeps them in files that begin with "._", as it does over WebDAV.
package smb

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mailsvb/go-fs/internal/config"
	"github.com/mailsvb/go-fs/internal/service"
	"github.com/mailsvb/go-fs/internal/vfs"
)

// loginGrace is how long a connection has to log in.
const loginGrace = 30 * time.Second

// Server accepts SMB connections.
type Server struct {
	// snapshot holds what a reload may swap. Every request reads it anew.
	snapshot atomic.Pointer[settings]
	root     *vfs.Root
	log      *slog.Logger

	// guid names this server to its clients, for as long as it runs.
	guid [16]byte
	// name is what the server calls itself.
	name string

	files *fileTable
	watch *watcher

	listener net.Listener
	bonjour  *responder

	wg sync.WaitGroup

	mu       sync.Mutex
	conns    map[*conn]struct{}
	sessions map[uint64]*session
	shutdown bool
}

// settings is the part of the server a reload can replace.
type settings struct {
	cfg config.SMB
	// users are the accounts by their name in lower case.
	users  map[string]*account
	shares []config.SMBShare
}

// account is one entry of [[users]] that sets smb.
type account struct {
	name     string
	password string
	perms    config.Permissions
	// own is the folder of the account, nil for one that sees the shares.
	own *vfs.Root
	// ownAt is where own is in the served folder, "" when it is elsewhere.
	ownAt string
}

func (s *Server) settings() *settings { return s.snapshot.Load() }

// New prepares a server. accounts are the [[users]] entries that set smb.
func New(cfg config.SMB, accounts []config.User, logger *slog.Logger) (*Server, error) {
	root, err := vfs.New(cfg.Basefolder)
	if err != nil {
		return nil, fmt.Errorf("general.baseFolderFiles: %w", err)
	}
	s := &Server{
		root:     root,
		log:      logger,
		name:     serverName(cfg),
		conns:    make(map[*conn]struct{}),
		sessions: make(map[uint64]*session),
	}
	rand.Read(s.guid[:])
	s.watch = newWatcher(logger)
	s.files = newFileTable()
	set, err := s.newSettings(cfg, accounts)
	if err != nil {
		return nil, err
	}
	s.snapshot.Store(set)
	return s, nil
}

func serverName(cfg config.SMB) string {
	if cfg.Name != "" {
		return cfg.Name
	}
	if name, err := os.Hostname(); err == nil && name != "" {
		name, _, _ = strings.Cut(name, ".")
		return name
	}
	return "go-fs"
}

func (s *Server) newSettings(cfg config.SMB, accounts []config.User) (*settings, error) {
	set := &settings{cfg: cfg, users: make(map[string]*account, len(accounts)), shares: cfg.OfferedShares()}
	for _, user := range accounts {
		key := strings.ToLower(user.Username)
		if set.users[key] != nil {
			return nil, fmt.Errorf("users %q is configured twice", user.Username)
		}
		resolved := &account{name: user.Username, password: user.Password, perms: user.Permissions()}
		if user.Password == "" {
			return nil, fmt.Errorf("users %q has no password, so it could never log in", user.Username)
		}
		if user.Basefolder != "" {
			own, err := vfs.New(user.Basefolder, vfs.Served(s.root.Base()))
			if err != nil {
				return nil, fmt.Errorf("users %q basefolder: %w", user.Username, err)
			}
			resolved.own = own
			resolved.ownAt = servedPath(s.root, own.Base())
		}
		set.users[key] = resolved
	}
	for _, share := range set.shares {
		if _, err := s.shareRoot(share); err != nil {
			s.log.Warn("the folder of an SMB share is not there, so the share is not offered",
				"share", share.Name, "folder", share.Folder, "error", err)
		}
	}
	return set, nil
}

// servedPath is where a folder on disk is in the served folder, "" when it
// is not in it.
func servedPath(root *vfs.Root, folder string) string {
	if folder == root.Base() {
		return "/"
	}
	rest, inside := strings.CutPrefix(folder, root.Base()+string(os.PathSeparator))
	if !inside {
		return ""
	}
	return "/" + strings.ReplaceAll(rest, string(os.PathSeparator), "/")
}

// shareRoot is the folder of a share. It is looked up when a client connects
// rather than kept, since a client may delete the folder and make it again. A
// link in the share that leads out of it is refused even where it stays in the
// served folder, or it would get past the list of who may see what.
func (s *Server) shareRoot(share config.SMBShare) (*vfs.Root, error) {
	target := s.root.Resolve("/", share.Folder)
	if !target.Valid {
		return nil, errors.New("the folder is not one of the served folder")
	}
	return vfs.New(target.Path, vfs.Served(s.root.Base()))
}

// Reload swaps the accounts, the shares and the limits. A client that is
// connected stays so, and what it asks for next is decided by the new ones.
func (s *Server) Reload(cfg config.SMB, accounts []config.User) error {
	current := s.settings().cfg
	if cfg.Enabled != current.Enabled || cfg.Port != current.Port || cfg.Address != current.Address ||
		cfg.Basefolder != current.Basefolder || cfg.Name != current.Name || cfg.Bonjour != current.Bonjour {
		return service.ErrNeedsRestart
	}
	next, err := s.newSettings(cfg, accounts)
	if err != nil {
		return err
	}
	s.snapshot.Store(next)
	return nil
}

// grant is what an account may do on a share, as it is configured now.
type grant struct {
	// share is the name of the share as it is configured, whatever spelling
	// the client asked for it by.
	share string
	perms config.Permissions
	// readOnly says that the share takes no change, whatever perms say.
	readOnly bool
	// folder is the path of the share in the served folder, "" when it is
	// not in it.
	folder string
	root   func() (*vfs.Root, error)
}

// visible are the shares an account sees.
func (set *settings) visible(user *account) []string {
	if user.own != nil {
		return []string{user.name}
	}
	var names []string
	for _, share := range set.shares {
		if len(share.AllowedUsers) == 0 || slices.Contains(share.AllowedUsers, user.name) {
			names = append(names, share.Name)
		}
	}
	return names
}

// grant looks up what the account may do on the share of that name, or nil
// when there is no such account or it sees no such share.
func (s *Server) grant(username, share string) *grant {
	set := s.settings()
	user := set.users[strings.ToLower(username)]
	if user == nil {
		return nil
	}
	if user.own != nil {
		if !strings.EqualFold(share, user.name) {
			return nil
		}
		return &grant{share: user.name, perms: user.perms, folder: user.ownAt, root: func() (*vfs.Root, error) { return user.own, nil }}
	}
	for _, offered := range set.shares {
		if strings.EqualFold(offered.Name, share) {
			if len(offered.AllowedUsers) > 0 && !slices.Contains(offered.AllowedUsers, user.name) {
				return nil
			}
			return &grant{share: offered.Name, perms: user.perms, readOnly: offered.ReadOnly, folder: offered.Folder,
				root: func() (*vfs.Root, error) { return s.shareRoot(offered) }}
		}
	}
	return nil
}

// password looks an account up for a login.
func (s *Server) password(username string) (name, password string, ok bool) {
	if user := s.settings().users[strings.ToLower(username)]; user != nil {
		return user.name, user.password, true
	}
	return "", "", false
}

// Start binds the listener and serves until ctx is cancelled.
func (s *Server) Start(ctx context.Context) error {
	cfg := s.settings().cfg
	listener, err := net.Listen("tcp", net.JoinHostPort(cfg.Address, strconv.Itoa(cfg.Port)))
	if err != nil {
		return err
	}
	s.listener = listener
	s.log.Info("smb listening", "protocol", "smb",
		"address", addressOf(listener.Addr()), "port", portOf(listener.Addr()))

	if cfg.Bonjour {
		// a network that takes no multicast is no reason not to serve
		responder, err := announce(s.name, cfg.Address, portOf(listener.Addr()), s.log)
		if err != nil {
			s.log.Warn("smb cannot be announced on the network", "error", err)
		}
		s.bonjour = responder
	}

	go func() {
		<-ctx.Done()
		_ = s.Shutdown(context.Background())
	}()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.accept(ctx)
	}()
	return nil
}

// Addr reports the bound address, which is useful when port 0 was asked for.
func (s *Server) Addr() net.Addr {
	if s.listener == nil {
		return nil
	}
	return s.listener.Addr()
}

// Shutdown closes the listener and drops every open connection.
func (s *Server) Shutdown(context.Context) error {
	s.mu.Lock()
	if s.shutdown {
		s.mu.Unlock()
		return nil
	}
	s.shutdown = true
	open := make([]*conn, 0, len(s.conns))
	for c := range s.conns {
		open = append(open, c)
	}
	s.mu.Unlock()

	if s.bonjour != nil {
		s.bonjour.close()
	}
	if s.listener != nil {
		_ = s.listener.Close()
	}
	for _, c := range open {
		_ = c.raw.Close()
	}
	s.wg.Wait()
	s.watch.close()
	return nil
}

// Connections reports how many connections are open, for tests.
func (s *Server) Connections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

func (s *Server) accept(ctx context.Context) {
	for {
		raw, err := s.listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
				return
			}
			s.log.Error("smb accept failed", "error", err)
			// out of file descriptors, most likely, which waiting may cure
			time.Sleep(50 * time.Millisecond)
			continue
		}
		c := newConn(s, raw)
		s.mu.Lock()
		if s.shutdown {
			s.mu.Unlock()
			_ = raw.Close()
			return
		}
		if limit := s.settings().cfg.MaxConnections; len(s.conns) >= limit {
			s.mu.Unlock()
			s.log.Info("smb connection refused, too many connections",
				"client", raw.RemoteAddr().String(), "maxConnections", limit)
			_ = raw.Close()
			continue
		}
		s.conns[c] = struct{}{}
		s.mu.Unlock()

		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() {
				s.mu.Lock()
				delete(s.conns, c)
				s.mu.Unlock()
			}()
			c.serve()
		}()
	}
}

// addSession gives a session its number and makes it known.
func (s *Server) addSession(sess *session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		var b [8]byte
		rand.Read(b[:])
		id := le.Uint64(b[:])
		if id == 0 || id == ^uint64(0) || s.sessions[id] != nil {
			continue
		}
		sess.id = id
		s.sessions[id] = sess
		return
	}
}

func (s *Server) dropSession(sess *session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, sess.id)
}

// supersede ends the session a client had before its connection broke, when it
// logs in again and names it: the files that one has open would be in its own
// way. Only the account the session belongs to can end it.
func (s *Server) supersede(previous uint64, by *session) {
	s.mu.Lock()
	old := s.sessions[previous]
	same := old != nil && old.conn != by.conn && old.user == by.user
	s.mu.Unlock()
	if !same {
		return
	}
	_ = old.conn.raw.Close()
	select {
	case <-old.conn.done:
	case <-time.After(2 * time.Second):
	}
}

func addressOf(addr net.Addr) string {
	if tcp, ok := addr.(*net.TCPAddr); ok {
		return tcp.IP.String()
	}
	return addr.String()
}

func portOf(addr net.Addr) int {
	if tcp, ok := addr.(*net.TCPAddr); ok {
		return tcp.Port
	}
	return 0
}

func addressOnly(remote string) string {
	if host, _, err := net.SplitHostPort(remote); err == nil {
		return host
	}
	return remote
}
