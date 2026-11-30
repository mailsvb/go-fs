// Package config reads and writes the go-fs configuration file.
//
// The file is TOML. Every key is optional: a value that is absent keeps the
// built-in default, which mirrors the defaults of the original Node
// implementation. Load therefore unmarshals onto a fully populated defaults
// struct rather than onto a zero value.
package config

import (
	"crypto/tls"
	_ "embed"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/mailsvb/go-fs/internal/vfs"
)

//go:embed template.toml
var template []byte

// Template returns the documented starter configuration.
func Template() []byte {
	return template
}

// Config is the whole configuration file.
type Config struct {
	General General `toml:"general"`
	Users   []User  `toml:"users"`
	Tokens  []Token `toml:"tokens"`
	FTP     FTP     `toml:"ftp"`
	FTPS    FTPS    `toml:"ftps"`
	SFTP    SFTP    `toml:"sftp"`
	HTTP    HTTP    `toml:"http"`
	HTTPS   HTTPS   `toml:"https"`
	TFTP    TFTP    `toml:"tftp"`
	NBD     NBD     `toml:"nbd"`
	// Servers are the remote hosts the file listing sends files to by name.
	Servers []Server `toml:"servers"`
	// Repositories are the package repositories go-fs keeps in folders the
	// http server serves.
	Repositories []Repository `toml:"repositories"`
	// Syncs keep folders the servers serve and folders of stored servers
	// alike, on a schedule.
	Syncs []Sync `toml:"syncs"`
}

// General holds what every server shares.
type General struct {
	// BaseFolderFiles is the folder every server serves. It has to be an
	// absolute path to a folder that exists.
	BaseFolderFiles string `toml:"baseFolderFiles"`
	// BaseFolderRegistry serves an OCI container registry under /v2/ on both
	// listeners of the http server and keeps its blobs, manifests and tags in
	// this folder. Empty turns the registry off. It has to be an absolute path
	// to an existing folder that neither is nor contains nor lies inside a
	// folder any server serves, since everything in it is managed by the
	// registry alone.
	BaseFolderRegistry string `toml:"baseFolderRegistry"`
	// BaseFolderDisks holds the disk images of the Disks page, which the NBD
	// server serves to QEMU and other NBD clients, all of them directly in
	// it. The Disks page is there only while the NBD server is on, and both
	// need it: empty turns them off. It has
	// to be an absolute path to a folder that neither is nor holds nor lies
	// inside any other folder of go-fs: nothing but the Disks page and the NBD
	// server may touch an image, since a file server that replaced one under
	// a running VM would corrupt its disk.
	BaseFolderDisks string `toml:"baseFolderDisks"`
	// BaseFolderTemp holds the not-yet-finalized bytes of an upload to the
	// http server: a chunked upload, an S3 object, a WebDAV file or a fetch.
	// It must neither be nor hold nor lie inside a folder any server serves
	// or the registry's: nothing in vfs or the directory listing filters
	// partial files out, so a staging file inside the served tree would be
	// visible and downloadable while still being written. Empty defaults to
	// a "go-fs-uploads" folder under the OS temp directory, created as
	// needed. It should stay on the same filesystem as BaseFolderFiles, so
	// finishing an upload is a fast, atomic rename rather than a slow or
	// outright-failing cross-device move.
	BaseFolderTemp string `toml:"baseFolderTemp"`
	// BaseFolderTrash is where what is deleted over the http server goes, by
	// the listing, WebDAV or S3, at the path it had in the served folder, so
	// that an administrator can restore it from the Trash page. Empty turns
	// the trash off and deletes for good. It must neither be nor hold nor lie
	// inside a folder any server serves, the registry's or the temp folder,
	// and should stay on the same filesystem as BaseFolderFiles, so moving
	// into it is a rename rather than a copy.
	BaseFolderTrash string `toml:"baseFolderTrash"`
	// TrashRetentionDays is how many days something stays in the trash
	// before it is deleted for good. 0 keeps it until it is deleted by hand.
	TrashRetentionDays int `toml:"trashRetentionDays"`

	// InternalAddress and ExternalAddress are the addresses this host is
	// reached at from inside the network and from outside it: http or https,
	// a host, an optional port and an optional path, without a slash at the
	// end. A share link is built on them rather than on the address the page
	// was opened at. With both set the Share dialog offers a choice between
	// the two; with one set that one is always used; with neither the page's
	// own address is.
	InternalAddress string `toml:"internalAddress"`
	ExternalAddress string `toml:"externalAddress"`

	// ReloadConfig watches the configuration file and applies what changes in
	// it without a restart. A file that does not parse or does not validate is
	// reported and ignored, so a half-written save cannot take a server down.
	ReloadConfig bool `toml:"reloadConfig"`
	// ReloadInterval is how many seconds pass between two checks of the file.
	ReloadInterval int `toml:"reloadInterval"`

	// LogLevel is one of debug, info, warn, error. Debug is the trace of
	// everything go-fs does: what crosses every interface, every file it
	// touches, every program it runs, with credentials masked. It can be
	// changed without a restart: a reload switches the running logger over.
	LogLevel string `toml:"logLevel"`
	// LogFormat is text or json. Changing it needs a restart.
	LogFormat string `toml:"logFormat"`

	// SSH is the SSH transport under the SFTP server and under sending a file
	// to another host from the listing.
	SSH SSH `toml:"ssh"`

	// Tools are the programs of the OS go-fs uses when it finds them, such
	// as yt-dlp, which lets Fetch download video and audio. An empty path is
	// looked for at startup and at every reload; a path that is set has to
	// be that program. A program found switches on what needs it.
	Tools Tools `toml:"tools"`

	// Cleanup are the folders kept from growing without bound, relative to
	// BaseFolderFiles. They are swept whichever servers are enabled.
	Cleanup []Cleanup `toml:"cleanup"`
}

// Tools are the paths of the programs of the OS go-fs uses when they are
// there. An empty path is looked for on the PATH and in the folders such a
// program is usually installed to; a path that is set has to be absolute and
// name the program itself, which is checked by running it with its version
// flag. Whatever needs a program is on while it is found, and off otherwise.
type Tools struct {
	// YtDlp is the path to yt-dlp, which lets Fetch download the video or the
	// audio of a YouTube link, and of the many other sites yt-dlp knows.
	// Empty looks for it.
	YtDlp string `toml:"ytDlp"`
	// FFmpeg is the path to ffmpeg, which yt-dlp uses to join the best video
	// with the best audio, and Fetch to turn audio into MP3. Without it a video is
	// fetched as the best single file the site offers, and audio as the
	// site sends it. Empty looks for it.
	FFmpeg string `toml:"ffmpeg"`
}

// SSH configures the SSH transport: the algorithms go-fs offers, for the SFTP
// server and for sending a file to another host, and the limits of the SFTP
// server's connections.
//
// An empty algorithm list stands for every algorithm golang.org/x/crypto/ssh
// implements and considers secure. A legacy one, such as ssh-rsa or
// diffie-hellman-group14-sha1, is offered only when it is listed, and listing
// one logs a warning at startup. On the server the client's order of
// preference decides among what both offer, so a list there only narrows the
// choice; sending a file, go-fs is the client and its order is the one that
// counts.
//
// The SSH library keeps the window of a channel at 2 MB, so a single transfer
// moves at most 2 MB per round trip: about 40 MB/s over a link with 50 ms of
// latency, whatever the cipher.
type SSH struct {
	// KeyExchanges are the key exchange algorithms, empty for the secure
	// default.
	KeyExchanges []string `toml:"keyExchanges"`
	// Ciphers are the ciphers, empty for the secure default. Sending a file
	// with the list empty, chacha20-poly1305 comes first on a processor
	// without AES instructions, where it is the faster one.
	Ciphers []string `toml:"ciphers"`
	// MACs are the message authentication codes, empty for the secure
	// default. AES-GCM and chacha20-poly1305 bring their own, so these only
	// matter with a CTR cipher.
	MACs []string `toml:"macs"`
	// PublicKeyAlgorithms are the kinds of key an account may log in to the
	// SFTP server with, empty for the secure default.
	PublicKeyAlgorithms []string `toml:"publicKeyAlgorithms"`
	// HostKeyAlgorithms are the kinds of host key a host may show when a file
	// is sent to it, and the signatures the SFTP server's own host key may be
	// made with, empty for the secure default. Only an RSA key has a choice:
	// ssh-rsa signs with SHA-1, rsa-sha2-256 and rsa-sha2-512 with SHA-2.
	HostKeyAlgorithms []string `toml:"hostKeyAlgorithms"`

	// LoginGraceTime is how many seconds a connection to the SFTP server has
	// to finish the handshake and log in, 0 disables it. Without it a client
	// that never logs in holds a connection slot until the idle timeout.
	LoginGraceTime int `toml:"loginGraceTime"`
	// MaxAuthTries is how many login attempts one connection may make. A
	// client offers every key it has, and each one counts.
	MaxAuthTries int `toml:"maxAuthTries"`
	// MaxSessions is how many sessions one connection may have open at once.
	MaxSessions int `toml:"maxSessions"`
	// MaxConnectionsPerHost is how many connections one address may have open
	// at once, 0 for no limit beside sftp.maxConnections.
	MaxConnectionsPerHost int `toml:"maxConnectionsPerHost"`
	// KeepAliveInterval is how many seconds pass between two keepalive
	// requests to a client, 0 disables them. They find a client that went
	// away without closing its connection, and keep a NAT mapping open.
	KeepAliveInterval int `toml:"keepAliveInterval"`
	// KeepAliveCountMax is how many keepalive intervals may pass without an
	// answer before the connection is closed.
	KeepAliveCountMax int `toml:"keepAliveCountMax"`
	// MaxPacketSize is the most bytes the SFTP server answers one read with.
	// The client decides how much it asks for, so a larger value only helps a
	// client set to ask for more than the 32768 every server supports.
	MaxPacketSize int `toml:"maxPacketSize"`
	// Banner is the text a client shows before it logs in, one line per
	// entry, empty for none.
	Banner []string `toml:"banner"`
}

// FTPS configures the TLS interface of the FTP server. It is a section of its
// own because TOML tables are top level; the folders, accounts and limits of
// [ftp] apply to this listener too.
type FTPS struct {
	// Enabled makes the server listen on Port and offer AUTH TLS on the plain
	// port. It is independent of FTP.Enabled: with that one off the server
	// serves implicit FTPS only.
	Enabled bool `toml:"enabled"`
	Port    int  `toml:"port"`
	// Cert and Key are PEM file paths. When both are empty a self-signed
	// certificate is generated at the first start and kept in the persistent
	// data file.
	Cert string `toml:"cert"`
	Key  string `toml:"key"`
}

// User is one entry of the [[users]] list, which every server draws its
// accounts from. An entry says which servers it may log in to, and its rights
// are one set that holds on all of them: a right granted once applies to FTP,
// SFTP and HTTP alike. There is no default account and no implicit one: a name
// that is not listed cannot log in anywhere. There is nothing special about the
// account named "anonymous": it is an ordinary entry that sets
// allowLoginWithoutPassword.
//
// The permission flags are pointers only so that Save can leave an unset key
// out of the file; every one of them denies by default.
type User struct {
	Username string `toml:"username"`
	Password string `toml:"password"`

	// FTP, SFTP and HTTP are the servers this account may log in to, each off
	// unless it is switched on. An entry that enables none is an account
	// nobody can use, which is a way to keep one without serving it.
	FTP  bool `toml:"ftp,omitempty"`
	SFTP bool `toml:"sftp,omitempty"`
	HTTP bool `toml:"http,omitempty"`
	// NBD lets a client certificate whose common name is this username attach
	// the disk images of the NBD server: read-only with
	// allowUserFileRetrieve, read-write with allowUserFileOverwrite as well.
	// The password plays no part in it.
	NBD bool `toml:"nbd,omitempty"`
	// S3 lets the account use the S3 API of the HTTP server, with its username
	// as the access key and its password as the secret key. It is independent
	// of HTTP, and the same Paths and rights apply to it.
	S3 bool `toml:"s3,omitempty"`
	// Registry lets the account push to and delete from the container
	// registry of the HTTP server (see General.BaseFolderRegistry), logging in
	// with its username and password, and pull from it where
	// http.registry.anonymousRead is off. It is independent of HTTP; Paths
	// and the rights below do not apply to it.
	Registry bool `toml:"registry,omitempty"`

	// Basefolder is the folder this account sees on FTP and SFTP instead of
	// the server's own. HTTP scopes an account by Paths instead and ignores
	// it.
	Basefolder string `toml:"basefolder,omitempty"`
	// Paths are regular expressions matched against an HTTP request path,
	// after it has been normalized, so that ".." cannot be used to slip past
	// one. An HTTP account with no pattern can reach nothing; FTP and SFTP
	// ignore them.
	Paths []string `toml:"paths,omitempty"`

	// AllowLoginWithoutPassword accepts the account on FTP with any password
	// or none. SSH and HTTP have no anonymous login, so it means nothing
	// there.
	AllowLoginWithoutPassword *bool `toml:"allowLoginWithoutPassword,omitempty"`
	// AuthorizedKeys are SSH public keys in authorized_keys format, one entry
	// per line as ssh-keygen writes them. They are how an SFTP account logs in
	// with a key instead of a password; the other servers ignore them.
	AuthorizedKeys []string `toml:"authorizedKeys,omitempty"`

	AllowUserFileCreate    *bool `toml:"allowUserFileCreate,omitempty"`
	AllowUserFileRetrieve  *bool `toml:"allowUserFileRetrieve,omitempty"`
	AllowUserFileOverwrite *bool `toml:"allowUserFileOverwrite,omitempty"`
	AllowUserFileDelete    *bool `toml:"allowUserFileDelete,omitempty"`
	AllowUserFolderDelete  *bool `toml:"allowUserFolderDelete,omitempty"`
	AllowUserFolderCreate  *bool `toml:"allowUserFolderCreate,omitempty"`

	// IsAdmin lets the account into the admin interface, the page that edits
	// this file, which the HTTP server serves at ?go-fs=admin. Reaching it
	// takes a session, so the account also has to set http.
	IsAdmin bool `toml:"isAdmin,omitempty"`
}

// Permissions resolves the user entry. Every right has to be granted
// explicitly: an account that sets none of the flags can log in and look
// around, and nothing else.
func (u User) Permissions() Permissions {
	return Permissions{
		Basefolder:      u.Basefolder,
		LoginNoPassword: boolOr(u.AllowLoginWithoutPassword, false),
		FileCreate:      boolOr(u.AllowUserFileCreate, false),
		FileRetrieve:    boolOr(u.AllowUserFileRetrieve, false),
		FileOverwrite:   boolOr(u.AllowUserFileOverwrite, false),
		FileDelete:      boolOr(u.AllowUserFileDelete, false),
		FolderDelete:    boolOr(u.AllowUserFolderDelete, false),
		FolderCreate:    boolOr(u.AllowUserFolderCreate, false),
	}
}

// Permissions is what a logged in session is allowed to do.
type Permissions struct {
	Basefolder      string
	LoginNoPassword bool
	FileCreate      bool
	FileRetrieve    bool
	FileOverwrite   bool
	FileDelete      bool
	FolderDelete    bool
	FolderCreate    bool
	// SelfUpdate lets a bearer token replace the go-fs binary; accounts never
	// have it, an admin updates through a session instead.
	SelfUpdate bool
	// Registry lets a bearer token use the container registry; accounts set
	// User.Registry instead.
	Registry bool
	// Sonos lets a bearer token have Sonos speakers play the files it may
	// read; accounts do so from a session instead.
	Sonos bool
	// HomeAssistant lets a bearer token use the Home Assistant API: browse
	// the repositories that set homeAssistant and control the speakers.
	HomeAssistant bool
}

// Token is a bearer token for the HTTP server: a credential a script or an API
// client sends as "Authorization: Bearer <token>" instead of a username and a
// password. Only the HTTP server reads tokens, on its plain and its TLS
// listener alike; FTP, SFTP and TFTP never see them.
//
// The file holds a hash of the token, never the token itself, so whoever reads
// the file or its backup cannot use one. The admin interface shows a new
// token once, when it creates it; a token that is lost is replaced, not
// recovered.
type Token struct {
	// Name labels the token in the admin interface and in the logs, where it
	// appears as "token:<name>".
	Name string `toml:"name"`
	// Hash is the SHA-256 of the token, hex encoded. The admin interface
	// fills it in when it creates a token.
	Hash string `toml:"hash"`
	// Expires is when the token stops being accepted, as an RFC 3339 time
	// such as 2026-12-31T23:59:59Z. A token without one never expires.
	Expires string `toml:"expires,omitempty"`

	// Paths are regular expressions matched against the request path, after
	// it has been normalized. A token with no pattern can reach nothing.
	Paths []string `toml:"paths,omitempty"`

	AllowUserFileCreate    *bool `toml:"allowUserFileCreate,omitempty"`
	AllowUserFileRetrieve  *bool `toml:"allowUserFileRetrieve,omitempty"`
	AllowUserFileOverwrite *bool `toml:"allowUserFileOverwrite,omitempty"`
	AllowUserFileDelete    *bool `toml:"allowUserFileDelete,omitempty"`
	AllowUserFolderDelete  *bool `toml:"allowUserFolderDelete,omitempty"`
	AllowUserFolderCreate  *bool `toml:"allowUserFolderCreate,omitempty"`

	// AllowSelfUpdate lets the token upload a new go-fs binary to
	// ?go-fs=update, which needs http.main.enableSelfUpdate as well. It is
	// independent of paths.
	AllowSelfUpdate *bool `toml:"allowSelfUpdate,omitempty"`

	// AllowRegistry lets the token push to, pull from and delete from the
	// container registry of the HTTP server, as an account that sets registry
	// does: docker login takes it as the password, with any username, and a
	// script may send it as the bearer token of every registry request. It is
	// independent of paths and of the rights above.
	AllowRegistry *bool `toml:"allowRegistry,omitempty"`

	// AllowSonos lets the token have Sonos speakers play the audio files it
	// may read, through ?go-fs=sonos, as a session does from the listing:
	// what Home Assistant calls to play a file or a folder. It needs
	// http.services.sonos as well, and allowUserFileRetrieve on the paths
	// played.
	AllowSonos *bool `toml:"allowSonos,omitempty"`

	// AllowHomeAssistant lets the token use the Home Assistant API below
	// /.go-fs/ha/, which the go-fs card of a Home Assistant dashboard calls:
	// browse the radio, jellyfin and subsonic repositories that set
	// homeAssistant, play their stations and tracks on Sonos speakers, and
	// control every speaker the server finds. It is independent of paths and
	// of the rights above: the repositories that set homeAssistant are what
	// it may read. Controlling the speakers needs http.services.sonos.
	AllowHomeAssistant *bool `toml:"allowHomeAssistant,omitempty"`
}

// Permissions resolves the token entry the way User.Permissions resolves an
// account: every right has to be granted explicitly.
func (t Token) Permissions() Permissions {
	return Permissions{
		FileCreate:    boolOr(t.AllowUserFileCreate, false),
		FileRetrieve:  boolOr(t.AllowUserFileRetrieve, false),
		FileOverwrite: boolOr(t.AllowUserFileOverwrite, false),
		FileDelete:    boolOr(t.AllowUserFileDelete, false),
		FolderDelete:  boolOr(t.AllowUserFolderDelete, false),
		FolderCreate:  boolOr(t.AllowUserFolderCreate, false),
		SelfUpdate:    boolOr(t.AllowSelfUpdate, false),
		Registry:      boolOr(t.AllowRegistry, false),
		Sonos:         boolOr(t.AllowSonos, false),
		HomeAssistant: boolOr(t.AllowHomeAssistant, false),
	}
}

// ExpiresAt is when the token stops being accepted, and false for a token that
// never expires. A value that does not parse is refused by Validate, so here it
// reads as already expired rather than as forever.
func (t Token) ExpiresAt() (time.Time, bool) {
	if t.Expires == "" {
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339, t.Expires)
	if err != nil {
		return time.Time{}, true
	}
	return at, true
}

// Server is a remote host the file listing can send a file to under a name,
// without whoever sends it typing the login or ever seeing the password. The
// admin interface adds and edits servers, and stores one only once it has
// logged in to it; the listing offers a server to a session that may send and
// whose account it admits (see Admits), and what may be done on one is what
// both the account and the server allow (see Rights).
type Server struct {
	// Name is what the Send File dialog lists the server as. It has to be
	// unique, whatever its case, and "Manual" is taken by the entry that
	// asks for a login instead.
	Name string `toml:"name"`
	// Type is the protocol the server is reached with: sftp, smb,
	// artifactory or registry.
	Type string `toml:"type"`
	// Host is the name or address of the server, without a scheme or a port,
	// for a type reached by a host and a login.
	Host string `toml:"host,omitempty"`
	// Port is where the server listens, the default of its type when not set.
	Port int `toml:"port,omitempty"`
	// Username and Password are the login on the server. The password is
	// kept as it is, the way an account's is, so the file has to be kept as
	// private as it is for those.
	Username string `toml:"username,omitempty"`
	Password string `toml:"password,omitempty"`
	// HostKeyFingerprint is the SHA-256 fingerprint of the key the server
	// showed when it was stored. A server that shows another is not logged in
	// to until it is edited and its new key accepted.
	HostKeyFingerprint string `toml:"hostKeyFingerprint,omitempty"`
	// URL is the address of a server of a type reached by one and a token,
	// as ArtifactoryURL reads it: https://acme.jfrog.io/artifactory.
	URL string `toml:"url,omitempty"`
	// Token is what such a server is logged in to with, as a Bearer token.
	// It is kept as it is, as the password is.
	Token string `toml:"token,omitempty"`

	// Auth is how a container registry is logged in to: "" or none for
	// not at all, basic with the username and the password, bearer with the
	// token (and the username, where the registry exchanges the token for
	// one of its own and wants one).
	Auth string `toml:"auth,omitempty"`
	// ClientCert and ClientKey are the certificate a container registry is
	// shown when it asks for one, for mutual TLS, as base64 of their PEM.
	// Both or neither. The key is kept as it is, as the password is.
	ClientCert string `toml:"clientCert,omitempty"`
	ClientKey  string `toml:"clientKey,omitempty"`
	// CACert are the certificates, base64 of their PEM, that the one of a
	// container registry is checked against in place of the roots of the
	// system: those of an internal CA.
	CACert string `toml:"caCert,omitempty"`
	// SkipVerify takes whatever certificate a container registry shows.
	SkipVerify bool `toml:"skipVerify,omitempty"`

	// VaultPath is a folder of the server that is a vault of Cryptomator:
	// what go-fs does on the server is then done in the vault, whose files
	// and names it encrypts and decrypts on the way, so that the server only
	// ever holds ciphertext. The vault is all go-fs sees of the server. A
	// path without a slash in front is from where the login starts. The
	// admin interface makes a new vault, or opens one the Cryptomator apps
	// made; they open the ones go-fs made. Empty for no vault.
	VaultPath string `toml:"vaultPath,omitempty"`
	// VaultPassword is what unlocks the vault. It is kept as it is, as the
	// password is, so the vault is only as private as this file.
	VaultPassword string `toml:"vaultPassword,omitempty"`

	// AllowedUsers are the accounts, by username, that may use the server:
	// see it in the menu, browse it, fetch from it and send to it. An
	// account that sets isAdmin may use every server whether it is named
	// here or not, so a server that names nobody is for those alone.
	AllowedUsers []string `toml:"allowedUsers,omitempty"`

	// The rights below are what go-fs may do on the server, for any account
	// and on top of what the account itself may; Rights resolves them. They
	// are pointers only so that Save can leave an unset key out of the file.

	// AllowDownload lets a file or a folder of the server be downloaded, and
	// a file of it be fetched into the served tree. Granted when not set.
	AllowDownload *bool `toml:"allowDownload,omitempty"`
	// AllowUpload lets a file be uploaded to the server, and sent to it with
	// Send File; a server without it is not offered there. Denied when not
	// set.
	AllowUpload *bool `toml:"allowUpload,omitempty"`
	// AllowCreate lets a folder be created on the server. Denied when not set.
	AllowCreate *bool `toml:"allowCreate,omitempty"`
	// AllowDelete lets a file or a folder of the server be deleted. Denied
	// when not set.
	AllowDelete *bool `toml:"allowDelete,omitempty"`
	// AllowRename lets a file or a folder of the server be renamed. Denied
	// when not set.
	AllowRename *bool `toml:"allowRename,omitempty"`
}

// Admits reports whether the account named username may use the server at
// all: an admin always may, any other account only when the server names it.
// Usernames are told apart by their case, as logging in tells them apart.
func (s Server) Admits(username string, isAdmin bool) bool {
	if isAdmin {
		return true
	}
	return slices.Contains(s.AllowedUsers, username)
}

// ServerRights are what go-fs may do on a stored server.
type ServerRights struct {
	// Download is downloading a file or a folder of the server, and
	// fetching a file of it into the served tree.
	Download bool
	// Upload is uploading a file to the server, and sending one to it.
	Upload bool
	// Create is creating a folder.
	Create bool
	// Delete is deleting a file or a folder.
	Delete bool
	// Rename is renaming a file or a folder.
	Rename bool
}

// Rights resolves the rights of the server entry: downloading unless it is
// switched off, the rest only once switched on.
func (s Server) Rights() ServerRights {
	return ServerRights{
		Download: boolOr(s.AllowDownload, true),
		Upload:   boolOr(s.AllowUpload, false),
		Create:   boolOr(s.AllowCreate, false),
		Delete:   boolOr(s.AllowDelete, false),
		Rename:   boolOr(s.AllowRename, false),
	}
}

// ServerType is a protocol a server may be reached with.
type ServerType struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// DefaultPort is where a server of the type is reached when none is named.
	DefaultPort int `json:"defaultPort"`
	// HostKey says the server shows a key that is accepted before a login.
	HostKey bool `json:"hostKey"`
	// Token says the server is reached by a URL and logged in to with a
	// Bearer token, rather than by a host, a port, a username and a password.
	Token bool `json:"token"`
	// Registry says the server is a container registry, reached by a URL and
	// logged in to as its Auth says, and only ever read: its images are
	// pulled from it.
	Registry bool `json:"registry"`
}

const (
	// ServerTypeSFTP is SFTP, over SSH with a password.
	ServerTypeSFTP = "sftp"
	// ServerTypeSMB is SMB 2 or 3, the file sharing of Windows and Samba,
	// logged in to by NTLM with a password.
	ServerTypeSMB = "smb"
	// ServerTypeArtifactory is the REST API of a JFrog Artifactory, over HTTP
	// or HTTPS with a Bearer token.
	ServerTypeArtifactory = "artifactory"
	// ServerTypeRegistry is a container registry, by the distribution API of
	// OCI, over HTTP or HTTPS: the registry page pulls its images.
	ServerTypeRegistry = "registry"
)

// The ways a container registry is logged in to.
const (
	RegistryAuthNone   = "none"
	RegistryAuthBasic  = "basic"
	RegistryAuthBearer = "bearer"
)

// ManualServer is the name the Send File dialog gives the login typed in, which
// no server may have.
const ManualServer = "Manual"

// ServerTypes are the protocols a server may name. Another one is added here
// and given an implementation in internal/remote.
var ServerTypes = []ServerType{
	{ID: ServerTypeSFTP, Label: "SFTP", DefaultPort: 22, HostKey: true},
	{ID: ServerTypeArtifactory, Label: "Artifactory", Token: true},
	{ID: ServerTypeSMB, Label: "SMB", DefaultPort: 445},
	{ID: ServerTypeRegistry, Label: "Container registry", Registry: true},
}

// ServerTypeOf looks a protocol up by its ID.
func ServerTypeOf(id string) (ServerType, bool) {
	for _, t := range ServerTypes {
		if t.ID == id {
			return t, true
		}
	}
	return ServerType{}, false
}

// UsableServers are the servers of the file the binary can reach: those of a
// protocol it knows.
func (c Config) UsableServers() []Server {
	var usable []Server
	for _, s := range c.Servers {
		if _, ok := ServerTypeOf(s.Type); ok {
			usable = append(usable, s)
		}
	}
	return usable
}

// RemoteHost reads the host of a remote server: trimmed, and out of the
// brackets an IPv6 address may come in. A URL, a login or a path is refused.
func RemoteHost(host string) (string, error) {
	host = strings.TrimSpace(host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	switch {
	case host == "":
		return "", errors.New("name the host")
	case strings.Contains(host, "://"):
		return "", errors.New("name the host alone, without a scheme")
	case strings.Contains(host, "@"):
		return "", errors.New("put the username into its own field rather than the host")
	case strings.ContainsAny(host, "/ \t\r\n"):
		return "", fmt.Errorf("%q is not a host name", host)
	}
	return host, nil
}

// VaultPath reads the folder of a server that is a vault: clean, "" for
// none, and a folder in the server rather than the top of it.
func VaultPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if strings.ContainsAny(raw, "\x00\r\n") {
		return "", fmt.Errorf("%q is not a folder", raw)
	}
	clean := path.Clean(raw)
	if clean == "." || clean == "/" {
		return "", errors.New("a vault is a folder of the server, not the top of it")
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("%q is above where the login starts", raw)
	}
	return clean, nil
}

// ArtifactoryURL reads the address of an Artifactory: http or https, a host,
// and the path its REST API is under, without a slash at its end. An address
// with no path is given /artifactory, where every Artifactory has it, so that
// https://acme.jfrog.io is enough; any other path is kept, for one behind a
// proxy that moved it.
func ArtifactoryURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("name the address of the server")
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return "", fmt.Errorf("%q is not an address", raw)
	case u.Scheme != "http" && u.Scheme != "https":
		return "", fmt.Errorf("%q has to begin with https:// or http://", raw)
	case u.Host == "" || u.Hostname() == "":
		return "", fmt.Errorf("%q names no host", raw)
	case u.User != nil:
		return "", errors.New("the address cannot hold a login; paste the token into its own field")
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		return "", fmt.Errorf("%q has to be the address alone, without a query", raw)
	}
	p := strings.TrimRight(u.EscapedPath(), "/")
	if p == "" {
		p = "/artifactory"
	}
	return u.Scheme + "://" + strings.ToLower(u.Host) + p, nil
}

// RegistryURL reads the address of a container registry: http or https, a
// host and an optional path its API is under, /v2/ being appended to it. An
// address without a scheme is https. A slash at the end is dropped and the
// host lowered, so that https://Acme.jfrog.io/ is https://acme.jfrog.io.
// A path is kept, for an Artifactory whose Docker API of one repository is
// at /artifactory/api/docker/<repository>.
func RegistryURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("name the address of the registry")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return "", fmt.Errorf("%q is not an address", raw)
	case u.Scheme != "http" && u.Scheme != "https":
		return "", fmt.Errorf("%q has to begin with https:// or http://", raw)
	case u.Host == "" || u.Hostname() == "":
		return "", fmt.Errorf("%q names no host", raw)
	case u.User != nil:
		return "", errors.New("the address cannot hold a login; put it into its own fields")
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		return "", fmt.Errorf("%q has to be the address alone, without a query", raw)
	}
	p := strings.TrimRight(u.EscapedPath(), "/")
	p = strings.TrimSuffix(p, "/v2")
	return u.Scheme + "://" + strings.ToLower(u.Host) + p, nil
}

// RegistryAuth is how a container registry is logged in to, none where the
// key is not set.
func (s Server) RegistryAuth() string {
	if s.Auth == "" {
		return RegistryAuthNone
	}
	return s.Auth
}

// validateRegistry checks a server that is a container registry.
func validateRegistry(where string, server Server) error {
	if address, err := RegistryURL(server.URL); err != nil {
		return fmt.Errorf("%s %q: url: %w", where, server.Name, err)
	} else if address != server.URL {
		return fmt.Errorf("%s %q: url %q has to be %q", where, server.Name, server.URL, address)
	}
	switch server.RegistryAuth() {
	case RegistryAuthNone:
		if server.Username != "" || server.Password != "" || server.Token != "" {
			return fmt.Errorf("%s %q: auth none takes no username, password or token", where, server.Name)
		}
	case RegistryAuthBasic:
		if server.Username == "" {
			return fmt.Errorf("%s %q: auth basic needs a username", where, server.Name)
		}
		if server.Token != "" {
			return fmt.Errorf("%s %q: auth basic takes a password, not a token", where, server.Name)
		}
	case RegistryAuthBearer:
		if strings.TrimSpace(server.Token) == "" {
			return fmt.Errorf("%s %q: auth bearer needs a token", where, server.Name)
		}
		if server.Password != "" {
			return fmt.Errorf("%s %q: auth bearer takes a token, not a password", where, server.Name)
		}
	default:
		return fmt.Errorf("%s %q: auth %q is not one of none, basic, bearer", where, server.Name, server.Auth)
	}
	if err := checkPair("clientCert", server.ClientCert, "clientKey", server.ClientKey); err != nil {
		return fmt.Errorf("%s %q: %w", where, server.Name, err)
	}
	if server.CACert != "" {
		if _, err := DecodeCertificate(server.CACert); err != nil {
			return fmt.Errorf("%s %q: caCert %w", where, server.Name, err)
		}
	}
	rights := server.Rights()
	if rights.Upload || rights.Create || rights.Delete || rights.Rename {
		return fmt.Errorf("%s %q: a container registry is only pulled from: "+
			"allowUpload, allowCreate, allowDelete and allowRename stay off", where, server.Name)
	}
	return nil
}

// ShareAddress reads general.internalAddress or general.externalAddress: http
// or https, a host, an optional port and an optional path, which a share link
// appends the file's path to. The scheme and the host are lowered and a slash
// at the end is dropped, so that https://Files.example.com/ and
// https://files.example.com are the same address. Empty stays empty: the key
// is not set.
func ShareAddress(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return "", fmt.Errorf("%q is not an address", raw)
	case u.Scheme != "http" && u.Scheme != "https":
		return "", fmt.Errorf("%q has to begin with https:// or http://", raw)
	case u.Host == "" || u.Hostname() == "":
		return "", fmt.Errorf("%q names no host", raw)
	case u.User != nil:
		return "", fmt.Errorf("%q cannot hold a login", raw)
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		return "", fmt.Errorf("%q has to be the address alone, without a query", raw)
	}
	return u.Scheme + "://" + strings.ToLower(u.Host) +
		strings.TrimRight(u.EscapedPath(), "/"), nil
}

// shareAddressOr is ShareAddress for a value that has been validated: the
// normalised address, or the value as it is should it not read.
func shareAddressOr(raw string) string {
	if address, err := ShareAddress(raw); err == nil {
		return address
	}
	return raw
}

// FindServer finds a server of a list by its name, whatever its case.
func FindServer(servers []Server, name string) (Server, bool) {
	for _, server := range servers {
		if strings.EqualFold(server.Name, name) {
			return server, true
		}
	}
	return Server{}, false
}

// FTPUsers, SFTPUsers, HTTPUsers, S3Users and NBDUsers are the entries a server serves:
// the ones that switch it on. Each server is handed its own list, so it never
// sees an account that is not meant for it.
func (c Config) FTPUsers() []User  { return c.usersFor(func(u User) bool { return u.FTP }) }
func (c Config) SFTPUsers() []User { return c.usersFor(func(u User) bool { return u.SFTP }) }
func (c Config) HTTPUsers() []User { return c.usersFor(func(u User) bool { return u.HTTP }) }
func (c Config) S3Users() []User   { return c.usersFor(func(u User) bool { return u.S3 }) }
func (c Config) NBDUsers() []User  { return c.usersFor(func(u User) bool { return u.NBD }) }

// HTTPServerUsers are the entries the HTTP server serves in any way: over
// http, over its S3 API, over its container registry or over several. The
// server tells them apart itself, by the http, s3 and registry switches of
// each entry.
func (c Config) HTTPServerUsers() []User {
	return c.usersFor(func(u User) bool { return u.HTTP || u.S3 || u.Registry })
}

func (c Config) usersFor(serves func(User) bool) []User {
	var users []User
	for _, user := range c.Users {
		if serves(user) {
			users = append(users, user)
		}
	}
	return users
}

// FTP configures the FTP server.
type FTP struct {
	// Enabled serves the plain control port. The TLS listener has its own
	// switch in [ftps]; the rest of this section applies to both.
	Enabled bool `toml:"enabled"`
	Port    int  `toml:"port"`
	// Address is the interface the control ports and the passive data ports
	// bind to. Empty binds every interface.
	Address string `toml:"address"`
	// Basefolder is general.baseFolderFiles, which Resolved hands the server.
	// It is no key of the section.
	Basefolder string `toml:"-"`

	MaxConnections int `toml:"maxConnections"`

	// PassiveMinPort and PassiveMaxPort bound the ports a passive data
	// connection is accepted on, which is the range a firewall in front of the
	// server has to open. It should be at least as wide as MaxConnections,
	// since a transfer holds one port for as long as it runs.
	PassiveMinPort int `toml:"passiveMinPort"`
	PassiveMaxPort int `toml:"passiveMaxPort"`
	// ActiveSourcePort is the local port an active data connection is opened
	// from, 0 to let the system pick one. RFC 959 uses 20, which is what a
	// firewall written for active FTP expects; on unix a port below 1024 needs
	// the privilege to bind it.
	ActiveSourcePort int `toml:"activeSourcePort"`
	// PassiveAddress is the address a PASV reply names, for a server behind
	// NAT or in a container whose own address is not the one clients reach it
	// at. Empty names the address the control connection arrived on, which is
	// right whenever there is nothing translating in between. It has to be an
	// IPv4 address, because that is all a PASV reply can carry; EPSV names no
	// address at all and is unaffected.
	PassiveAddress string `toml:"passiveAddress"`

	IdleTimeout int `toml:"idleTimeout"`
	DataTimeout int `toml:"dataTimeout"`
	// TransferIdleTimeout is how many seconds a running transfer may move
	// nothing before it is dropped, 0 disables it. It bounds a transfer by how
	// long it stalls rather than by how long it takes, so a download of any
	// size finishes while a client that stops reading gives its slot back
	// instead of holding one until it disconnects.
	TransferIdleTimeout int `toml:"transferIdleTimeout"`
	MaxCommandLength    int `toml:"maxCommandLength"`
	// LoginFailureDelay is the delay in seconds before a wrong password is
	// answered, which slows down guessing.
	LoginFailureDelay int `toml:"loginFailureDelay"`

	// AllowFtpBounce permits PORT and EPRT to name a host other than the
	// client (RFC 2577).
	AllowFtpBounce bool `toml:"allowFtpBounce"`
	// AllowForeignDataConnection permits passive data connections from a
	// different address than the control connection.
	AllowForeignDataConnection bool `toml:"allowForeignDataConnection"`
}

// SFTP configures the SFTP server, which is the SFTP subsystem of an SSH
// server. Its accounts are the entries of [[users]] that set sftp; each of
// those needs a password or at least one authorized key, and
// allowLoginWithoutPassword has no meaning here, because SSH has no equivalent
// of an anonymous login.
type SFTP struct {
	Enabled bool `toml:"enabled"`
	Port    int  `toml:"port"`
	// Address is the interface the listener binds to. Empty binds every one.
	Address string `toml:"address"`
	// Basefolder is general.baseFolderFiles, which Resolved hands the server.
	// It is no key of the section.
	Basefolder string `toml:"-"`

	// HostKey is the SSH host key itself rather than a path to it, base64 of
	// its PEM encoding, so that the whole configuration stays in one file.
	// When it is empty a key is generated at the first start and kept in the
	// persistent data file, so that it only changes when that file is lost.
	HostKey string `toml:"hostkey"`

	MaxConnections int `toml:"maxConnections"`
	// IdleTimeout is the number of seconds without any SFTP request after
	// which a connection is closed, 0 disables it. Keepalives do not count:
	// a connection they keep alive is still idle.
	IdleTimeout int `toml:"idleTimeout"`
	// LoginFailureDelay is the delay in seconds before a wrong password is
	// answered, which slows down guessing.
	LoginFailureDelay int `toml:"loginFailureDelay"`
}

// HTTP configures the HTTP file server: browsing and downloading with GET,
// uploading with PUT, removing with DELETE, creating a folder with MKCOL and
// renaming with MOVE.
//
// Access has two layers. Every request needs an account, except a GET or a
// HEAD whose path matches one of PathsWithoutAuth: a request that changes
// something, or a WebDAV listing, always needs one. Such a request has to be
// answered by one of the [[users]] entries that set http, and that account's
// own paths and rights then decide what it may do.
type HTTP struct {
	// HTTPMain is [http.main]: the listener, the admin interface, self update,
	// the share link key and the proxies in front of the server.
	HTTPMain `toml:"main"`
	// HTTPConnection is [http.connection]: the limits of a connection and of
	// an upload, and the paths that need no account.
	HTTPConnection `toml:"connection"`
	// HTTPAuth is [http.auth]: the browser login and the lock against
	// guessing passwords.
	HTTPAuth `toml:"auth"`
	// HTTPServices is [http.services]: what the server answers besides files,
	// S3, WebDAV, Jellyfin and Sonos.
	HTTPServices `toml:"services"`
	// HTTPRegistry is [http.registry]: anonymous pulls from the container
	// registry and the signers whose signatures it checks.
	HTTPRegistry `toml:"registry"`

	// Basefolder is general.baseFolderFiles, which Resolved hands the server.
	// It is no key of the section.
	Basefolder string `toml:"-"`
	// RegistryBaseFolder is general.baseFolderRegistry, which Resolved hands
	// the server. It is no key of the section.
	RegistryBaseFolder string `toml:"-"`
	// DisksFolder is general.baseFolderDisks, where the Disks page keeps the
	// disk images, and NBDPort the port the NBD server serves them on. Both
	// are empty while the NBD server is off, which turns the Disks page off
	// with it. Resolved hands both to the server; neither is a key of the
	// section.
	DisksFolder string `toml:"-"`
	NBDPort     int    `toml:"-"`
	// UploadStagingFolder is general.baseFolderTemp, which Resolved hands the
	// server.
	UploadStagingFolder string `toml:"-"`
	// TrashFolder is general.baseFolderTrash and TrashRetentionDays is
	// general.trashRetentionDays, which Resolved hands the server.
	TrashFolder        string `toml:"-"`
	TrashRetentionDays int    `toml:"-"`
	// ShareInternalAddress and ShareExternalAddress are
	// general.internalAddress and general.externalAddress, normalised, which
	// Resolved hands the server for the Share dialog.
	ShareInternalAddress string `toml:"-"`
	ShareExternalAddress string `toml:"-"`
	// JellyfinFolders are the folders of the jellyfin repositories, which
	// Resolved hands the server: only an account reads them, and Jellyfin
	// clients are answered while there is one.
	JellyfinFolders []string `toml:"-"`
	// JellyfinName is the name Jellyfin clients are told the server has, the
	// names of the jellyfin repositories, and JellyfinURL the address they
	// are told to reach it at, the first url one of them sets; Resolved
	// hands both to the server.
	JellyfinName string `toml:"-"`
	JellyfinURL  string `toml:"-"`
	// SubsonicFolders are the folders of the subsonic repositories, which
	// Resolved hands the server: only an account reads them, and
	// OpenSubsonic clients are answered while there is one.
	SubsonicFolders []string `toml:"-"`
	// MediaSources are the radio, jellyfin and subsonic repositories, which
	// Resolved hands the server for the Radio page and Home Assistant.
	MediaSources []MediaSource `toml:"-"`
	// YtDlp and FFmpeg are the programs of general.tools that were found,
	// with the version they report, or nothing for one that was not; Resolved
	// hands them to the server. Fetch offers video and audio while YtDlp is.
	YtDlp  Tool `toml:"-"`
	FFmpeg Tool `toml:"-"`
}

// HTTPMain is [http.main]: where the server listens, the admin interface,
// self update, the key share links are signed with and the proxies in front
// of the server.
type HTTPMain struct {
	// Enabled serves the plain port. The TLS listener has its own switch in
	// [https]; the rest of [http] applies to both.
	Enabled bool `toml:"enabled"`
	Port    int  `toml:"port"`
	// Address is the interface both listeners bind to. Empty binds every one.
	Address string `toml:"address"`
	// EnableAdminInterface serves the web interface that edits this file at
	// ?go-fs=admin on both listeners. It is reachable only by an account that
	// sets isAdmin and has logged in through the browser; the page carries
	// every password in the file, so it belongs on the https listener.
	EnableAdminInterface bool `toml:"enableAdminInterface"`
	// EnableSelfUpdate accepts a new go-fs binary at ?go-fs=update, which then
	// replaces the running one and restarts it. Only a file signed with a key
	// built into this binary is accepted, and only from a token that sets
	// allowSelfUpdate or from the session of an account that sets isAdmin.
	// The admin interface then also asks GitHub for the latest release, says
	// when it is newer, and installs it at the press of a button.
	EnableSelfUpdate bool `toml:"enableSelfUpdate"`
	// ShareLinkSecret is the key a file's share link is signed with: a link
	// carries ?key= with an HMAC-SHA512 over the file's path, modification
	// time and size, which lets anyone holding it download that one file
	// without an account until the file changes. It is generated and written
	// into this file at the first start; changing it revokes every link handed
	// out so far.
	ShareLinkSecret string `toml:"shareLinkSecret"`
	// TrustedProxies are the addresses, or CIDR ranges, of the proxies in front
	// of this server. A request from one of them is recorded under the client
	// in X-Forwarded-For, and X-Forwarded-Proto says whether the session cookie
	// is marked Secure. From anywhere else both headers are ignored.
	TrustedProxies []string `toml:"trustedProxies"`
}

// HTTPConnection is [http.connection]: the limits of a connection and of an
// upload, and the paths a GET needs no account for.
type HTTPConnection struct {
	MaxConnections int `toml:"maxConnections"`
	// ReadTimeout, WriteTimeout and IdleTimeout are seconds, 0 disables one.
	// WriteTimeout is off by default: it would cap the duration of a download.
	// ReadTimeout does the equivalent job for an upload, but as an idle
	// timeout rather than a hard cap: it is how long a PUT may go without any
	// data arriving, reset on every chunk received, so it does not cut off a
	// large upload that is merely slow.
	ReadTimeout  int `toml:"readTimeout"`
	WriteTimeout int `toml:"writeTimeout"`
	IdleTimeout  int `toml:"idleTimeout"`
	// MaxUploadSize is the largest accepted body in bytes, 0 means no limit.
	MaxUploadSize int64 `toml:"maxUploadSize"`
	// MaxChunkSize is the largest a single Content-Range chunk of an upload
	// may be, in bytes. It exists so that a reverse proxy with a hard
	// per-request duration or body-size cap (Cloudflare's ~100 second rule
	// was the motivating case) never sees a request large enough to trip it:
	// a large file is still accepted, just never in one request. 0 disables
	// chunked upload — a PUT carrying Content-Range is then refused.
	MaxChunkSize int64 `toml:"maxChunkSize"`
	// PathsWithoutAuth are regular expressions; a GET or a HEAD whose path
	// matches one of them needs no account. Every other path needs one
	// whatever its method, which is the default: an empty list makes the whole
	// server private and "^/" makes reading everything public. A folder of a
	// jellyfin repository needs an account even where one of these matches it.
	PathsWithoutAuth []string `toml:"pathsWithoutAuth"`
}

// HTTPAuth is [http.auth]: how long a browser login lasts, the key it is
// signed with, and the lock against guessing passwords.
type HTTPAuth struct {
	// SessionTokenLifetime is how long a browser that logged in with the
	// login form stays logged in without being used, in seconds. Every
	// request it makes in the second half of that window renews its token,
	// so a browser in use is not logged out by it. It bounds a token that
	// cannot be withdrawn: a signed token is accepted until it runs out,
	// whoever holds it.
	SessionTokenLifetime int `toml:"httpSessionTokenLifetime"`
	// SessionMaxLifetime is how long a login lasts at most, in seconds,
	// counted from the login however busy the browser has been since. No
	// renewal reaches beyond it. A value below SessionTokenLifetime is taken
	// as SessionTokenLifetime.
	SessionMaxLifetime int `toml:"httpSessionMaxLifetime"`
	// SessionTokenSecret is the key the login tokens are signed with, base64
	// of at least 32 random bytes:
	//   head -c 32 /dev/urandom | base64
	// It is generated and written into this file at the first start, so a
	// login survives a restart and an update. Changing it logs every browser
	// out. Should the file not be writable, a key is generated for every run
	// instead.
	SessionTokenSecret string `toml:"httpSessionTokenSecret"`
	// LoginFailureDelay is the delay in seconds before a rejected request is
	// answered, which slows down guessing.
	LoginFailureDelay int `toml:"loginFailureDelay"`
	// LoginAttempts is how many wrong passwords a client address may send in
	// LoginLockout seconds before it is refused. 0 turns the lock off.
	LoginAttempts int `toml:"loginAttempts"`
	// LoginLockout is how long a locked client is refused, in seconds. It is
	// also the window the attempts are counted over.
	LoginLockout int `toml:"loginLockout"`
}

// HTTPServices is [http.services]: what the server answers besides the files
// themselves, on both listeners.
type HTTPServices struct {
	// Files serves the files of Basefolder on both listeners: the listing,
	// the file methods, WebDAV, S3, share links and Play on Sonos. Off, the
	// http server answers the registry, the admin interface, the Disks and
	// Trash pages and the music repositories, and nothing of the folder.
	Files bool `toml:"files"`
	// EnableS3 answers requests signed with AWS Signature Version 4 as the S3
	// API, on both listeners. Every folder directly in Basefolder is a bucket,
	// found by its name ignoring case, in the one region, S3Region, and only
	// the accounts that set s3 may use it.
	EnableS3 bool `toml:"enableS3"`
	// WebDAV answers WebDAV on the paths of the served folder, on both
	// listeners, so that Explorer and Finder mount it as a drive. To a WebDAV
	// client DELETE then removes a folder with everything in it and MOVE moves
	// across folders and onto a name that is taken; to everyone else they
	// mean what they always did. The rights are the same for both.
	WebDAV bool `toml:"webdav"`
	// WebDAVClients are what the User-Agent of a WebDAV client contains,
	// compared ignoring case: the clients that get the WebDAV meaning of
	// PUT, DELETE and MOVE. A request with a Depth or an If header gets it
	// whatever it names.
	WebDAVClients []string `toml:"webdavClients"`
	// JellyfinDiscovery answers the Jellyfin clients that look for a server
	// on the local network, by a broadcast to UDP port 7359, with the address
	// of this one, while there is a jellyfin repository.
	JellyfinDiscovery bool `toml:"jellyfinDiscovery"`
	// Sonos offers Play on Sonos on the audio files of the listing, to a
	// session of an account that may read them. The server finds the
	// speakers of the local network by SSDP and tells one to play a file,
	// which the speaker then fetches from this server by a link that needs no
	// login and lasts for a few hours: the plain listener, or
	// general.internalAddress where that is set, has to be reachable from the
	// speakers.
	Sonos bool `toml:"sonos"`
	// SonosSpeakers are addresses of speakers, as host or host:port, which
	// are asked directly besides those a search finds: for speakers on a
	// network the search does not reach.
	SonosSpeakers []string `toml:"sonosSpeakers"`
	// SonosDiscoveryInterval is how often, in seconds, the server searches
	// the network for speakers in the background, while Sonos is on. The
	// speakers found are kept, and every request takes them from what was
	// kept rather than searching itself; a search asked for by hand counts.
	// 600, ten minutes, when not set; at least 10.
	SonosDiscoveryInterval int `toml:"sonosDiscoveryInterval"`
	// HomeAssistantOrigins are the origins, such as
	// https://ha.example.com, whose pages may call the Home Assistant API
	// below /.go-fs/ha/, which the go-fs card of a Home Assistant dashboard
	// does from the browser. Empty lets any origin call it: the API takes
	// nothing but a bearer token that sets allowHomeAssistant, which a
	// browser never sends by itself.
	HomeAssistantOrigins []string `toml:"homeAssistantOrigins"`
}

// DefaultSonosDiscoveryInterval is how often the speakers are searched for
// when http.services.sonosDiscoveryInterval is not set, in seconds.
const DefaultSonosDiscoveryInterval = 600

// minSonosDiscoveryInterval is the shortest interval accepted: a search
// sends to every interface and waits for the answers.
const minSonosDiscoveryInterval = 10

// SonosInterval is how often the speakers are searched for.
func (h HTTPServices) SonosInterval() time.Duration {
	if h.SonosDiscoveryInterval == 0 {
		return DefaultSonosDiscoveryInterval * time.Second
	}
	return time.Duration(h.SonosDiscoveryInterval) * time.Second
}

// HTTPRegistry is [http.registry]: who may pull from the container registry,
// and the signers whose signatures it checks.
type HTTPRegistry struct {
	// RegistryAnonymousRead lets anyone pull from the registry without
	// credentials. With it off, pulling takes an account that sets registry,
	// as pushing and deleting always do.
	RegistryAnonymousRead bool `toml:"anonymousRead"`
	// RegistryTrust is [[http.registry.trust]]: the signers whose
	// signatures the container registry verifies.
	RegistryTrust []RegistryTrust `toml:"trust"`
	// ImageSign is [[http.registry.imagesign]]: the signers whose
	// signatures in the labels of an image the container registry checks,
	// and what it refuses for them.
	ImageSign []ImageSign `toml:"imagesign"`
}

// S3Region is the one region the S3 API of the HTTP server answers for. It is
// not a key of the file, because there is nothing to choose between.
const S3Region = "us-east-1"

// DefaultWebDAVClients are what the User-Agent of the clients that mount a
// WebDAV folder contains: Explorer, Finder, Office, davfs2 and GNOME on Linux,
// and the mount tools of Cyberduck, rclone and WinSCP. A fresh list each call,
// so that a configuration that appends to its own does not change the next.
func DefaultWebDAVClients() []string {
	return []string{"Microsoft-WebDAV-MiniRedir", "WebDAVFS", "WebDAVLib", "Microsoft Office",
		"davfs2", "gvfs", "Cyberduck", "Mountain Duck", "rclone", "WinSCP"}
}

// HTTPS configures the TLS interface of the HTTP server. It is a section of
// its own because TOML tables are top level; the folder, accounts and limits
// of [http] apply to this listener too.
type HTTPS struct {
	// Enabled makes the server listen on Port. It is independent of
	// HTTP.Enabled: with that one off the server serves HTTPS only.
	Enabled bool `toml:"enabled"`
	Port    int  `toml:"port"`
	// Cert and Key are PEM file paths. When both are empty a self-signed
	// certificate is generated at the first start and kept in the persistent
	// data file.
	Cert string `toml:"cert"`
	Key  string `toml:"key"`
}

// Cleanup keeps a folder from growing without bound: everything but the Keep
// newest files in it is deleted, once an hour.
type Cleanup struct {
	Path string `toml:"path"`
	Keep int    `toml:"keep"`
}

// TFTP configures the TFTP server.
type TFTP struct {
	Enabled bool   `toml:"enabled"`
	Port    int    `toml:"port"`
	Address string `toml:"address"`
	// Basefolder is general.baseFolderFiles, which Resolved hands the server.
	// It is no key of the section.
	Basefolder string `toml:"-"`

	AllowRead            bool `toml:"allowRead"`
	AllowWrite           bool `toml:"allowWrite"`
	AllowOverwrite       bool `toml:"allowOverwrite"`
	AllowCreateDirectory bool `toml:"allowCreateDirectory"`

	MaxConnections        int   `toml:"maxConnections"`
	MaxConnectionsPerHost int   `toml:"maxConnectionsPerHost"`
	Timeout               int   `toml:"timeout"`
	MaxTimeout            int   `toml:"maxTimeout"`
	Retries               int   `toml:"retries"`
	TransferTimeout       int   `toml:"transferTimeout"`
	MaxBlockSize          int   `toml:"maxBlockSize"`
	MaxWindowSize         int   `toml:"maxWindowSize"`
	MaxFileSize           int64 `toml:"maxFileSize"`
}

// NBD configures the NBD server, which serves the disk images of
// general.baseFolderDisks to QEMU and other NBD clients, one image to a
// connection, by its file name as the export name. Every connection has to
// switch to TLS before it may do anything else, and has to show a client
// certificate that ClientCA issued: its common name is the username of a
// [[users]] entry that sets nbd, whose rights decide what it may do.
//
// go-fs issues no certificate itself. Cert and ClientCA come from a CA of
// your own, since QEMU checks the server's certificate against the CA it is
// given and refuses one that is not a CA's.
type NBD struct {
	Enabled bool `toml:"enabled"`
	Port    int  `toml:"port"`
	// Address is the interface the listener binds to. Empty binds every one.
	Address string `toml:"address"`
	// DisksFolder is general.baseFolderDisks, which Resolved hands the
	// server. It is no key of the section.
	DisksFolder string `toml:"-"`

	// Cert and Key are the certificate the server shows and its private key,
	// base64 of the PEM. Both are required: there is no self-signed
	// fallback, because QEMU would refuse it.
	Cert string `toml:"cert"`
	Key  string `toml:"key"`
	// ClientCA is the certificate of the CA, or several of them, that a
	// client certificate has to be issued by, base64 of the PEM.
	ClientCA string `toml:"clientCA"`
	// ClientCRL is a certificate revocation list of that CA, base64 of the
	// PEM. A certificate it lists is refused, and a connection that logged in
	// with one is closed when the list arrives. Empty revokes nothing.
	ClientCRL string `toml:"clientCRL"`

	// AllowedClients are the addresses or CIDR ranges a connection is
	// accepted from. Empty accepts every address.
	AllowedClients []string `toml:"allowedClients"`
	MaxConnections int      `toml:"maxConnections"`
	// HandshakeTimeout is how many seconds a client has from connecting to
	// having chosen its image.
	HandshakeTimeout int `toml:"handshakeTimeout"`
	// KeepAlive is how many seconds a connection may be silent before TCP
	// keepalive probes start; a client that stopped answering is dropped
	// about fifteen seconds later, and the image it held is free again.
	KeepAlive int `toml:"keepAlive"`
}

// Default returns the configuration that applies when nothing is set. Only the
// http server is on, every server listens on 127.0.0.1 alone and on a port
// above 1024, so that a fresh install runs without privileges and exposes
// nothing to the network until its configuration says so.
func Default() Config {
	return Config{
		General: General{
			TrashRetentionDays: 30,
			ReloadConfig:       true,
			ReloadInterval:     5,
			LogLevel:           "info",
			LogFormat:          "text",
			SSH: SSH{
				LoginGraceTime:    30,
				MaxAuthTries:      6,
				MaxSessions:       10,
				KeepAliveInterval: 60,
				KeepAliveCountMax: 3,
				MaxPacketSize:     MinSFTPPacketSize,
			},
		},
		FTP: FTP{
			Port:                8021,
			Address:             "127.0.0.1",
			MaxConnections:      10,
			PassiveMinPort:      1024,
			PassiveMaxPort:      1034,
			ActiveSourcePort:    0,
			IdleTimeout:         600,
			DataTimeout:         5,
			TransferIdleTimeout: 300,
			MaxCommandLength:    4096,
			LoginFailureDelay:   1,
		},
		FTPS: FTPS{
			Port: 8990,
		},
		SFTP: SFTP{
			Port:              8022,
			Address:           "127.0.0.1",
			MaxConnections:    10,
			IdleTimeout:       600,
			LoginFailureDelay: 1,
		},
		HTTP: HTTP{
			HTTPMain: HTTPMain{
				Enabled:              true,
				Port:                 8080,
				Address:              "127.0.0.1",
				EnableAdminInterface: true,
			},
			HTTPConnection: HTTPConnection{
				MaxConnections: 100,
				ReadTimeout:    120,
				IdleTimeout:    120,
				MaxChunkSize:   50 << 20, // 50 MB
			},
			HTTPAuth: HTTPAuth{
				SessionTokenLifetime: 8 * 60 * 60,      // 8 hours idle
				SessionMaxLifetime:   7 * 24 * 60 * 60, // 7 days from the login
				LoginFailureDelay:    1,
				LoginAttempts:        5,
				LoginLockout:         60,
			},
			HTTPServices: HTTPServices{
				Files:                  true,
				EnableS3:               true,
				WebDAVClients:          DefaultWebDAVClients(),
				SonosDiscoveryInterval: DefaultSonosDiscoveryInterval,
			},
			HTTPRegistry: HTTPRegistry{
				RegistryAnonymousRead: true,
			},
		},
		HTTPS: HTTPS{
			Port: 8443,
		},
		TFTP: TFTP{
			Port:                  8069,
			Address:               "127.0.0.1",
			AllowRead:             true,
			AllowCreateDirectory:  true,
			MaxConnections:        10,
			MaxConnectionsPerHost: 5,
			Timeout:               5,
			MaxTimeout:            60,
			Retries:               3,
			TransferTimeout:       300,
			MaxBlockSize:          1468,
			MaxWindowSize:         16,
		},
		NBD: NBD{
			Port:             10809,
			Address:          "127.0.0.1",
			MaxConnections:   16,
			HandshakeTimeout: 10,
			KeepAlive:        15,
		},
	}
}

// Parse unmarshals data onto the defaults and stops there. It is what an editor
// of this file wants: the sections say what the file says, so that writing the
// result back does not turn an inherited value into an explicit one.
func Parse(data []byte) (Config, error) {
	cfg := Default()
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	var old legacy
	if err := toml.Unmarshal(data, &old); err != nil {
		return cfg, err
	}
	if cfg.General.BaseFolderFiles == "" {
		cfg.General.BaseFolderFiles = old.General.Basefolder
	}
	if cfg.General.BaseFolderRegistry == "" {
		cfg.General.BaseFolderRegistry = old.HTTP.RegistryBaseFolder
	}
	if cfg.General.BaseFolderTemp == "" {
		cfg.General.BaseFolderTemp = old.HTTP.UploadStagingFolder
	}
	if err := readFlatHTTP(data, &cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// httpKey is a key of one of the tables of [http], which a file written before
// [http] had its tables sets directly in [http].
type httpKey struct {
	// table is the name of its table, "main", and key its name in it, "port"
	table, key string
	// field is the name of its field, which HTTP and flatHTTP both promote
	field string
	// replacement is, for a key of droppedHTTPKeys, the key that took its
	// place and starts at its default
	replacement string
}

// droppedHTTPKeys are keys a file written before [http] had its tables sets
// directly in [http] that no table reads any more. Migrate removes them with
// their comments, and what they said is not carried over.
var droppedHTTPKeys = []httpKey{
	{table: "registry", key: "registryAnonymousRead", replacement: "http.registry.anonymousRead"},
}

// httpKeys are the keys of the tables of [http], table by table in the order
// they are declared, made from the tables themselves so that they cannot fall
// behind them.
var httpKeys = func() []httpKey {
	var keys []httpKey
	httpType := reflect.TypeOf(HTTP{})
	for i := range httpType.NumField() {
		table := httpType.Field(i)
		if !table.Anonymous {
			continue
		}
		tableName, _, _ := strings.Cut(table.Tag.Get("toml"), ",")
		for j := range table.Type.NumField() {
			field := table.Type.Field(j)
			key, _, _ := strings.Cut(field.Tag.Get("toml"), ",")
			// a list of tables, [[http.registry.trust]], came after the
			// tables and was never a key of [http]
			repeated := field.Type.Kind() == reflect.Slice && field.Type.Elem().Kind() == reflect.Struct
			if key != "" && key != "-" && !repeated {
				keys = append(keys, httpKey{table: tableName, key: key, field: field.Name})
			}
		}
	}
	return keys
}()

// flatHTTP is [http] as a file written before its tables has it: the keys of
// every table directly in it.
type flatHTTP struct {
	HTTP struct {
		HTTPMain
		HTTPConnection
		HTTPAuth
		HTTPServices
		HTTPRegistry
	} `toml:"http"`
}

// readFlatHTTP gives cfg the keys of the tables of [http] that data sets
// directly in [http], where a version before the tables read them, unless
// their table sets them as well, which wins. Such a file loads as it did until
// Migrate has moved them into their tables.
func readFlatHTTP(data []byte, cfg *Config) error {
	flat := flatHTTPKeys(data)
	if len(flat) == 0 {
		return nil
	}
	var old flatHTTP
	if err := toml.Unmarshal(data, &old); err != nil {
		return err
	}
	from := reflect.ValueOf(old.HTTP)
	into := reflect.ValueOf(&cfg.HTTP).Elem()
	for _, key := range flat {
		if !key.shadowed && key.replacement == "" {
			into.FieldByName(key.field).Set(from.FieldByName(key.field))
		}
	}
	return nil
}

// flatKey is a key of a table of [http] a file sets directly in [http]: as
// the file spells it, and whether its table sets it as well.
type flatKey struct {
	httpKey
	spelled  string
	shadowed bool
}

// flatHTTPKeys are the keys of the tables of [http] that data sets directly in
// [http], in the order of httpKeys, and then those of droppedHTTPKeys. go-toml reads a key and a table in any
// case, so they are matched in any case here as well.
func flatHTTPKeys(data []byte) []flatKey {
	var tree map[string]any
	if err := toml.Unmarshal(data, &tree); err != nil {
		return nil
	}
	section, _ := foldGet(tree, "http")
	httpTable, _ := section.(map[string]any)
	if len(httpTable) == 0 {
		return nil
	}
	var found []flatKey
	for _, key := range slices.Concat(httpKeys, droppedHTTPKeys) {
		spelled := ""
		for name, value := range httpTable {
			if _, isTable := value.(map[string]any); !isTable && strings.EqualFold(name, key.key) {
				spelled = name
			}
		}
		if spelled == "" {
			continue
		}
		table, _ := foldGet(httpTable, key.table)
		tableMap, _ := table.(map[string]any)
		_, shadowed := foldGet(tableMap, key.key)
		found = append(found, flatKey{key, spelled, shadowed})
	}
	return found
}

// foldGet is the value of name in table, matched in any case.
func foldGet(table map[string]any, name string) (any, bool) {
	if value, ok := table[name]; ok {
		return value, true
	}
	for key, value := range table {
		if strings.EqualFold(key, name) {
			return value, true
		}
	}
	return nil, false
}

// legacy are the keys a file written before baseFolderFiles,
// baseFolderRegistry and baseFolderTemp named the folders by. Parse reads them
// where the new key is not set, so that such a file loads as it did until
// Migrate has renamed them.
type legacy struct {
	General struct {
		Basefolder string `toml:"basefolder"`
	} `toml:"general"`
	HTTP struct {
		RegistryBaseFolder  string `toml:"registryBaseFolder"`
		UploadStagingFolder string `toml:"uploadStagingFolder"`
	} `toml:"http"`
}

// retired names the keys a configuration file may still hold and what replaced
// them. A file that sets one is read rather than refused — go-toml ignores a
// key no field claims — so the only thing left to do is say so, which is what
// RetiredKeys is for.
var retired = map[string]string{
	"http.sessionTimeout": "http.auth.httpSessionTokenLifetime",
	// the accounts of every server are one list now
	"ftp.users":  "[[users]] with ftp = true",
	"sftp.users": "[[users]] with sftp = true",
	"http.users": "[[users]] with http = true",
	// the [log] section moved into [general]
	"log.level":  "general.logLevel",
	"log.format": "general.logFormat",
	// the admin interface is served by the http server and logs in with one
	// of its accounts, so it has no listener and no account of its own
	"general.adminInterfaceEnabled":  "http.main.enableAdminInterface",
	"general.adminInterfaceAddress":  "http.main.address",
	"general.adminInterfacePort":     "http.main.port or https.port",
	"general.adminInterfaceUseHttps": "https.enabled",
	"general.adminUsername":          "[[users]] with isAdmin = true",
	"general.adminPassword":          "[[users]] with isAdmin = true",
	"general.adminCert":              "https.cert",
	"general.adminKey":               "https.key",
	// every http account may log in through the browser, and the session
	// cookie is scoped to the root
	"users.cookie":     "nothing: every http account may log in through the browser",
	"users.cookiePath": "nothing: the session cookie is always scoped to /",
	// the folder sweep is not part of the http server
	"http.cleanup": "[[general.cleanup]], whose paths are relative to general.baseFolderFiles",
	// every write and every WebDAV listing needs an account, and what an
	// account may do is decided by its rights
	"http.methodsRequireAuth": "nothing: every path needs an account unless http.connection.pathsWithoutAuth lists it",
	// every path needs an account by default, and the paths that do not are
	// listed instead
	"http.pathsRequireAuth": "http.connection.pathsWithoutAuth: every path needs an account unless it matches one of those",
	// every server serves the one folder
	"ftp.basefolder":  "general.baseFolderFiles",
	"sftp.basefolder": "general.baseFolderFiles",
	"http.basefolder": "general.baseFolderFiles",
	"tftp.basefolder": "general.baseFolderFiles",
}

// RetiredKeys reports the retired keys a file still sets, each as
// "old is ignored, use new". It parses loosely into a tree of tables and
// reports nothing for a file it cannot read: this is a courtesy on top of a
// configuration that has already loaded, not a check of its own.
//
// A section is either one table or, as [[users]] is, an array of them; a key
// set in any entry of the array is reported once.
func RetiredKeys(data []byte) []string {
	var tree map[string]any
	if err := toml.Unmarshal(data, &tree); err != nil {
		return nil
	}
	found := make([]string, 0, len(retired))
	for key, replacement := range retired {
		section, name, _ := strings.Cut(key, ".")
		if setsKey(tree[section], name) {
			found = append(found, fmt.Sprintf("%s is ignored, use %s", key, replacement))
		}
	}
	sort.Strings(found)
	return found
}

// setsKey reports whether a loosely parsed section, a table or an array of
// tables, sets name anywhere in it.
func setsKey(section any, name string) bool {
	switch section := section.(type) {
	case map[string]any:
		_, set := section[name]
		return set
	case []any:
		for _, entry := range section {
			if table, ok := entry.(map[string]any); ok {
				if _, set := table[name]; set {
					return true
				}
			}
		}
	case []map[string]any:
		for _, table := range section {
			if _, set := table[name]; set {
				return true
			}
		}
	}
	return false
}

// Load reads path onto the defaults, makes the folders it names that are not
// there yet and validates the result.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Default(), err
	}
	cfg, err := Parse(data)
	if err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	cfg = cfg.Resolved()
	if err := cfg.MakeFolders(); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// Resolved is a copy that hands general.baseFolderFiles to every server and
// general.baseFolderRegistry, general.baseFolderTemp and the trash to the
// http server, which is where they read them from. None is a key of their
// sections, so nothing that is written back to the file carries what this
// fills in.
//
// The copy is shallow, which is safe because only plain fields are written.
func (c Config) Resolved() Config {
	c.FTP.Basefolder = c.General.BaseFolderFiles
	c.SFTP.Basefolder = c.General.BaseFolderFiles
	c.HTTP.Basefolder = c.General.BaseFolderFiles
	c.TFTP.Basefolder = c.General.BaseFolderFiles
	c.HTTP.RegistryBaseFolder = c.General.BaseFolderRegistry
	c.NBD.DisksFolder = c.General.BaseFolderDisks
	// the Disks page manages what the NBD server serves, and has nothing to
	// do while it is off
	if c.nbdOn() {
		c.HTTP.DisksFolder = c.General.BaseFolderDisks
		c.HTTP.NBDPort = c.NBD.Port
	}
	c.HTTP.UploadStagingFolder = c.General.BaseFolderTemp
	c.HTTP.TrashFolder = c.General.BaseFolderTrash
	c.HTTP.TrashRetentionDays = c.General.TrashRetentionDays
	// Validate has accepted both, so an error here cannot happen; the raw
	// value is kept should it ever
	c.HTTP.ShareInternalAddress = shareAddressOr(c.General.InternalAddress)
	c.HTTP.ShareExternalAddress = shareAddressOr(c.General.ExternalAddress)
	c.HTTP.JellyfinFolders = c.JellyfinFolders()
	c.HTTP.JellyfinName, c.HTTP.JellyfinURL = c.JellyfinServer()
	c.HTTP.SubsonicFolders = c.SubsonicFolders()
	c.HTTP.MediaSources = c.MediaSources()
	c.HTTP.YtDlp = FindTool(ToolYtDlp, c.General.Tools.YtDlp)
	c.HTTP.FFmpeg = FindTool(ToolFFmpeg, c.General.Tools.FFmpeg)
	return c
}

// Save writes the configuration back as TOML.
func Save(path string, cfg Config) error {
	data, err := toml.Marshal(cfg)
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, data, 0o600)
}

// exampleSecrets are the passwords this project prints in its own
// documentation and starter configuration. One of them in a live file is not a password at all:
// it is on every page anyone reads before installing this.
var exampleSecrets = map[string]bool{"admin": true, "doe": true, "mustermann": true}

// ExampleAccounts names the accounts whose password is one of those, so that a
// server never comes up quietly protected by a password anyone can look up. It
// covers the servers that are switched off too, since the day they are switched
// on is not the day anyone rereads the passwords.
func (c Config) ExampleAccounts() []string {
	var found []string
	note := func(where, name string) {
		found = append(found, fmt.Sprintf("%s %q", where, name))
	}
	for i, user := range c.Users {
		if exampleSecrets[user.Password] {
			note(fmt.Sprintf("users[%d]", i), user.Username)
		}
	}
	return found
}

// LooseFilePermissions reports a configuration file that anyone but its owner
// can read, and the mode it has. The file holds every password and every
// private key in one place, so it deserves what a private key deserves. It is
// reported rather than refused, since a container image with one owner and one
// process is a legitimate reason not to care.
//
// Windows has no such bits to read: the mode the standard library reports there
// is synthesised, so nothing is claimed about it.
func LooseFilePermissions(path string) (os.FileMode, bool) {
	if runtime.GOOS == "windows" {
		return 0, false
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	mode := info.Mode().Perm()
	return mode, mode&0o077 != 0
}

// Validate reports configuration that cannot work.
func (c Config) Validate() error {
	switch c.General.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("general.logLevel %q is not one of debug, info, warn, error", c.General.LogLevel)
	}
	switch c.General.LogFormat {
	case "text", "json":
	default:
		return fmt.Errorf("general.logFormat %q is not one of text, json", c.General.LogFormat)
	}
	if c.General.ReloadInterval < 1 {
		return errors.New("general.reloadInterval has to be at least 1")
	}
	if err := c.General.SSH.validate(); err != nil {
		return err
	}
	if c.sftpOn() && c.General.SSH.LoginGraceTime > 0 &&
		c.General.SSH.LoginGraceTime <= c.SFTP.LoginFailureDelay {
		return errors.New("general.ssh.loginGraceTime has to be longer than sftp.loginFailureDelay, " +
			"or every wrong password would end the login")
	}
	if c.General.BaseFolderFiles != "" && !filepath.IsAbs(c.General.BaseFolderFiles) {
		return fmt.Errorf("general.baseFolderFiles %q has to be an absolute path",
			c.General.BaseFolderFiles)
	}
	if err := c.validateTemp(); err != nil {
		return err
	}
	if err := c.validateTrash(); err != nil {
		return err
	}
	if err := c.validateDisks(); err != nil {
		return err
	}
	if err := c.General.Tools.validate(); err != nil {
		return err
	}
	if _, err := ShareAddress(c.General.InternalAddress); err != nil {
		return fmt.Errorf("general.internalAddress: %w", err)
	}
	if _, err := ShareAddress(c.General.ExternalAddress); err != nil {
		return fmt.Errorf("general.externalAddress: %w", err)
	}
	for i, entry := range c.General.Cleanup {
		if entry.Path == "" {
			return fmt.Errorf("general.cleanup[%d] has no path", i)
		}
		if entry.Keep < 0 {
			return fmt.Errorf("general.cleanup[%d].keep cannot be negative", i)
		}
	}
	if !c.ftpOn() && !c.sftpOn() && !c.HTTP.Enabled && !c.HTTPS.Enabled && !c.tftpOn() && !c.nbdOn() {
		return errors.New("no server is enabled, nothing to do")
	}
	// every server serves this one folder, so whichever is on needs it
	if err := checkFolder("general.baseFolderFiles", c.General.BaseFolderFiles); err != nil {
		return err
	}
	if err := c.validateUsers(); err != nil {
		return err
	}
	if err := c.validateTokens(); err != nil {
		return err
	}
	if err := c.validateServers(); err != nil {
		return err
	}
	if err := c.validateRepositories(); err != nil {
		return err
	}
	if err := c.validateSyncs(); err != nil {
		return err
	}
	if c.ftpOn() {
		if err := c.validateFTP(); err != nil {
			return err
		}
	}
	if c.sftpOn() {
		if err := c.SFTP.validate(); err != nil {
			return err
		}
	}
	if c.HTTP.Enabled || c.HTTPS.Enabled {
		if err := c.validateHTTP(); err != nil {
			return err
		}
	}
	if c.tftpOn() {
		if err := c.TFTP.validate(); err != nil {
			return err
		}
	}
	if c.nbdOn() {
		if err := c.validateNBD(); err != nil {
			return err
		}
	}
	return nil
}

// ftpOn, sftpOn, tftpOn and nbdOn report a server that is enabled.
func (c Config) ftpOn() bool  { return c.FTP.Enabled || c.FTPS.Enabled }
func (c Config) sftpOn() bool { return c.SFTP.Enabled }
func (c Config) tftpOn() bool { return c.TFTP.Enabled }
func (c Config) nbdOn() bool  { return c.NBD.Enabled }

// validateUsers checks the account list. The rules that hold for every entry
// are checked first; what a server needs of its accounts is checked only for
// the entries that switch it on, so a key-only SFTP account is not asked for
// the password an HTTP account needs. It runs whether or not that server is
// enabled: the entry is what is wrong, and -check should say so before the day
// the server is switched on.
func (c Config) validateUsers() error {
	seen := map[string]bool{}
	for i, user := range c.Users {
		where := fmt.Sprintf("users[%d]", i)
		if user.Username == "" {
			return fmt.Errorf("%s has no username", where)
		}
		// every server resolves an account by name on every request, so two
		// entries with the same name would make which rights apply a matter
		// of order
		if seen[user.Username] {
			return fmt.Errorf("%s: %q is configured twice", where, user.Username)
		}
		seen[user.Username] = true

		ftp := user.FTP
		sftp := user.SFTP
		if (ftp || sftp) && user.Basefolder != "" {
			if err := checkFolder(where+".basefolder", user.Basefolder); err != nil {
				return err
			}
			if c.reservesFolder(user.Basefolder) {
				return fmt.Errorf("%s %q is in the folder %s of general.baseFolderFiles, which go-fs keeps for itself",
					where+".basefolder", user.Basefolder, vfs.ReservedName)
			}
		}
		if sftp {
			// the keys are parsed here as well as at startup, so that -check
			// reports a key that would stop the server rather than passing it
			for k, entry := range user.AuthorizedKeys {
				if err := checkAuthorizedKey(entry); err != nil {
					return fmt.Errorf("%s.authorizedKeys[%d]: %w", where, k, err)
				}
			}
			if user.Password == "" && len(user.AuthorizedKeys) == 0 {
				return fmt.Errorf("%s %q has neither a password nor an authorized key, "+
					"so it could never log in to sftp", where, user.Username)
			}
		}
		if user.HTTP || user.S3 {
			server := "http"
			if !user.HTTP {
				server = "s3"
			}
			if user.Password == "" {
				return fmt.Errorf("%s %q has no password, which %s needs", where, user.Username, server)
			}
			for k, pattern := range user.Paths {
				if _, err := regexp.Compile(pattern); err != nil {
					return fmt.Errorf("%s.paths[%d]: %w", where, k, err)
				}
			}
		}
		// the username is the access key, and a signature names it in a
		// "Credential=<key>/<date>/<region>/s3/aws4_request" field, which a
		// slash, a comma or a space would cut short
		if user.S3 && strings.ContainsAny(user.Username, "/, \t\r\n") {
			return fmt.Errorf("%s %q sets s3, and an S3 access key cannot hold a slash, "+
				"a comma or white space", where, user.Username)
		}
		if user.Registry {
			if user.Password == "" {
				return fmt.Errorf("%s %q has no password, which registry needs", where, user.Username)
			}
			// HTTP Basic splits the credentials at the first colon, so a name
			// that holds one could never be sent
			if strings.Contains(user.Username, ":") {
				return fmt.Errorf("%s %q sets registry, and a registry username cannot hold a colon",
					where, user.Username)
			}
		}
		if user.NBD {
			if err := validateNBDUser(where, user); err != nil {
				return err
			}
		}
		// the admin interface is reached with a session, and only an http
		// account ever holds one
		if user.IsAdmin && !user.HTTP {
			return fmt.Errorf("%s %q sets isAdmin but not http, "+
				"which the admin interface needs to log in", where, user.Username)
		}
	}
	return nil
}

// validateTokens checks the bearer tokens. Like validateUsers it runs whether
// or not the HTTP server is enabled.
func (c Config) validateTokens() error {
	names := map[string]bool{}
	hashes := map[string]bool{}
	for i, token := range c.Tokens {
		where := fmt.Sprintf("tokens[%d]", i)
		if token.Name == "" {
			return fmt.Errorf("%s has no name", where)
		}
		if names[token.Name] {
			return fmt.Errorf("%s: %q is configured twice", where, token.Name)
		}
		names[token.Name] = true
		if !ValidTokenHash(token.Hash) {
			return fmt.Errorf("%s %q: hash has to be the hex encoded SHA-256 of the token, "+
				"64 characters", where, token.Name)
		}
		// two entries with the same hash are one token with two sets of rights
		if hashes[strings.ToLower(token.Hash)] {
			return fmt.Errorf("%s %q has the same hash as another token", where, token.Name)
		}
		hashes[strings.ToLower(token.Hash)] = true
		if token.Expires != "" {
			if _, err := time.Parse(time.RFC3339, token.Expires); err != nil {
				return fmt.Errorf("%s %q: expires %q is not an RFC 3339 time "+
					"such as 2026-12-31T23:59:59Z", where, token.Name, token.Expires)
			}
		}
		for k, pattern := range token.Paths {
			if _, err := regexp.Compile(pattern); err != nil {
				return fmt.Errorf("%s.paths[%d]: %w", where, k, err)
			}
		}
	}
	return nil
}

// validateServers checks the remote servers. Like validateUsers it runs
// whether or not the HTTP server is enabled.
func (c Config) validateServers() error {
	names := map[string]bool{}
	for i, server := range c.Servers {
		where := fmt.Sprintf("servers[%d]", i)
		name := strings.TrimSpace(server.Name)
		if name == "" {
			return fmt.Errorf("%s has no name", where)
		}
		if name != server.Name {
			return fmt.Errorf("%s %q: the name cannot begin or end with a space", where, server.Name)
		}
		// the dialog lists the servers by name, and offers the login typed in
		// under this one
		if strings.EqualFold(name, ManualServer) {
			return fmt.Errorf("%s: %q is the name of the login typed in, and cannot be a server's", where, server.Name)
		}
		if names[strings.ToLower(name)] {
			return fmt.Errorf("%s: %q is configured twice", where, server.Name)
		}
		names[strings.ToLower(name)] = true
		// an account that is not configured (any more) is left alone, so
		// removing one does not make the file fail to load
		for k, user := range server.AllowedUsers {
			if strings.TrimSpace(user) == "" {
				return fmt.Errorf("%s %q: allowedUsers[%d] is empty", where, server.Name, k)
			}
			if strings.TrimSpace(user) != user {
				return fmt.Errorf("%s %q: allowedUsers %q cannot begin or end with a space", where, server.Name, user)
			}
		}
		if vault, err := VaultPath(server.VaultPath); err != nil {
			return fmt.Errorf("%s %q: vaultPath: %w", where, server.Name, err)
		} else if vault != server.VaultPath {
			return fmt.Errorf("%s %q: vaultPath %q has to be %q", where, server.Name, server.VaultPath, vault)
		}
		if (server.VaultPath == "") != (server.VaultPassword == "") {
			return fmt.Errorf("%s %q: vaultPath and vaultPassword are set together or not at all", where, server.Name)
		}
		if server.Type == ServerTypeRegistry && server.VaultPath != "" {
			return fmt.Errorf("%s %q: a container registry holds no vault", where, server.Name)
		}
		kind, ok := ServerTypeOf(server.Type)
		if !ok {
			known := make([]string, len(ServerTypes))
			for k, t := range ServerTypes {
				known[k] = t.ID
			}
			return fmt.Errorf("%s %q: type %q is not one of %s", where, server.Name, server.Type, strings.Join(known, ", "))
		}
		if kind.Registry {
			if err := validateRegistry(where, server); err != nil {
				return err
			}
			continue
		}
		if kind.Token {
			if address, err := ArtifactoryURL(server.URL); err != nil {
				return fmt.Errorf("%s %q: url: %w", where, server.Name, err)
			} else if address != server.URL {
				return fmt.Errorf("%s %q: url %q has to be %q", where, server.Name, server.URL, address)
			}
			if strings.TrimSpace(server.Token) == "" {
				return fmt.Errorf("%s %q has no token", where, server.Name)
			}
			continue
		}
		if host, err := RemoteHost(server.Host); err != nil {
			return fmt.Errorf("%s %q: %w", where, server.Name, err)
		} else if host != server.Host {
			return fmt.Errorf("%s %q: host %q has to be %q", where, server.Name, server.Host, host)
		}
		if server.Port < 0 || server.Port > 65535 {
			return fmt.Errorf("%s %q: %d is not a port", where, server.Name, server.Port)
		}
		if server.Username == "" {
			return fmt.Errorf("%s %q has no username", where, server.Name)
		}
		if kind.HostKey && !strings.HasPrefix(server.HostKeyFingerprint, "SHA256:") {
			return fmt.Errorf("%s %q: hostKeyFingerprint has to be the SHA256: fingerprint of the key "+
				"the server shows; the admin interface fills it in", where, server.Name)
		}
	}
	return nil
}

// validateHTTP checks the HTTP service, whose settings straddle [http] and
// [https] the way the FTP ones straddle [ftp] and [ftps].
func (c Config) validateHTTP() error {
	if c.HTTP.Enabled {
		if err := checkPort("http.main.port", c.HTTP.Port); err != nil {
			return err
		}
	}
	if c.HTTPS.Enabled {
		if err := checkPort("https.port", c.HTTPS.Port); err != nil {
			return err
		}
		if err := checkPair("https.cert", c.HTTPS.Cert, "https.key", c.HTTPS.Key); err != nil {
			return err
		}
	}
	h := c.HTTP
	if err := checkAddress("http.main.address", h.Address); err != nil {
		return err
	}
	if h.MaxConnections < 1 {
		return errors.New("http.connection.maxConnections has to be at least 1")
	}
	// 0 would hand out tokens that have already expired
	if h.SessionTokenLifetime < 1 {
		return errors.New("http.auth.httpSessionTokenLifetime has to be at least 1")
	}
	// one shorter than httpSessionTokenLifetime is raised to it rather than
	// refused, so that a file written before the cap existed, which may set a
	// lifetime longer than the default cap, still starts
	if h.SessionMaxLifetime < 1 {
		return errors.New("http.auth.httpSessionMaxLifetime has to be at least 1")
	}
	// checked here rather than at the first login, so that a key too short to
	// sign with is reported by -check and not by a user who cannot log in
	if h.SessionTokenSecret != "" {
		if _, err := DecodeSessionSecret(h.SessionTokenSecret); err != nil {
			return fmt.Errorf("http.auth.httpSessionTokenSecret: %w", err)
		}
	}
	if h.ShareLinkSecret != "" && len(h.ShareLinkSecret) < MinShareSecret {
		return fmt.Errorf("http.main.shareLinkSecret has to be at least %d characters", MinShareSecret)
	}
	if h.LoginAttempts < 0 {
		return errors.New("http.auth.loginAttempts cannot be negative")
	}
	if h.LoginLockout < 1 {
		return errors.New("http.auth.loginLockout has to be at least 1")
	}
	for i, proxy := range h.TrustedProxies {
		if _, err := ParseProxy(proxy); err != nil {
			return fmt.Errorf("http.main.trustedProxies[%d]: %w", i, err)
		}
	}
	for i, speaker := range h.SonosSpeakers {
		if _, err := SonosSpeaker(speaker); err != nil {
			return fmt.Errorf("http.services.sonosSpeakers[%d]: %w", i, err)
		}
	}
	if h.SonosDiscoveryInterval != 0 && h.SonosDiscoveryInterval < minSonosDiscoveryInterval {
		return fmt.Errorf("http.services.sonosDiscoveryInterval has to be at least %d seconds", minSonosDiscoveryInterval)
	}
	for i, origin := range h.HomeAssistantOrigins {
		if _, err := HomeAssistantOrigin(origin); err != nil {
			return fmt.Errorf("http.services.homeAssistantOrigins[%d]: %w", i, err)
		}
	}
	if h.MaxUploadSize < 0 {
		return errors.New("http.connection.maxUploadSize cannot be negative")
	}
	if h.MaxChunkSize < 0 {
		return errors.New("http.connection.maxChunkSize cannot be negative")
	}
	if h.MaxUploadSize > 0 && h.MaxChunkSize > 0 && h.MaxChunkSize > h.MaxUploadSize {
		return errors.New("http.connection.maxChunkSize cannot be larger than http.connection.maxUploadSize")
	}
	for i, pattern := range h.PathsWithoutAuth {
		if _, err := regexp.Compile(pattern); err != nil {
			return fmt.Errorf("http.connection.pathsWithoutAuth[%d]: %w", i, err)
		}
	}
	if err := c.validateRegistry(); err != nil {
		return err
	}
	if err := c.validateRegistryTrust(); err != nil {
		return err
	}
	return c.validateImageSign()
}

// validateRegistry checks general.baseFolderRegistry. The registry is the only
// thing that may write to its folder: a served folder that overlapped it would
// let a file upload replace a blob under its digest, or a listing show them.
func (c Config) validateRegistry() error {
	folder := c.General.BaseFolderRegistry
	if folder == "" {
		return nil
	}
	if !filepath.IsAbs(folder) {
		return fmt.Errorf("general.baseFolderRegistry %q has to be an absolute path", folder)
	}
	if err := checkFolder("general.baseFolderRegistry", folder); err != nil {
		return err
	}
	served := []struct{ name, folder string }{
		{"general.baseFolderFiles", c.General.BaseFolderFiles},
		{"general.baseFolderDisks", c.disksFolder()},
	}
	for i, user := range c.Users {
		served = append(served, struct{ name, folder string }{
			fmt.Sprintf("users[%d].basefolder", i), user.Basefolder})
	}
	registry := comparablePath(folder)
	for _, other := range served {
		if other.folder == "" {
			continue
		}
		if overlaps(registry, comparablePath(other.folder)) {
			return fmt.Errorf("general.baseFolderRegistry %q overlaps %s %q; "+
				"it has to be a folder of its own", folder, other.name, other.folder)
		}
	}
	return nil
}

// validateTemp checks general.baseFolderTemp. Nothing filters a partial upload
// out of a listing, so a temp folder that overlapped a served folder would show
// one while it is written, and one that overlapped the registry's would be
// taken for its content. It need not exist: the http server makes it when it
// first stages an upload.
func (c Config) validateTemp() error {
	folder := c.General.BaseFolderTemp
	if folder == "" {
		return nil
	}
	if !filepath.IsAbs(folder) {
		return fmt.Errorf("general.baseFolderTemp %q has to be an absolute path", folder)
	}
	others := []struct{ name, folder string }{
		{"general.baseFolderFiles", c.General.BaseFolderFiles},
		{"general.baseFolderRegistry", c.General.BaseFolderRegistry},
		{"general.baseFolderDisks", c.disksFolder()},
	}
	for i, user := range c.Users {
		others = append(others, struct{ name, folder string }{
			fmt.Sprintf("users[%d].basefolder", i), user.Basefolder})
	}
	temp := comparablePath(folder)
	for _, other := range others {
		if other.folder == "" {
			continue
		}
		if overlaps(temp, comparablePath(other.folder)) {
			return fmt.Errorf("general.baseFolderTemp %q overlaps %s %q; "+
				"it has to be a folder of its own", folder, other.name, other.folder)
		}
	}
	return nil
}

// validateTrash checks general.baseFolderTrash and its retention. What is in
// the trash has left the served tree and the rights that guard it, so a trash
// that overlapped a served folder would hand it back to anyone who may read
// there, and one that overlapped the registry's or the temp folder would be
// swept by them. It need not exist: it is made with the other folders.
func (c Config) validateTrash() error {
	if c.General.TrashRetentionDays < 0 {
		return errors.New("general.trashRetentionDays cannot be negative")
	}
	folder := c.General.BaseFolderTrash
	if folder == "" {
		return nil
	}
	if !filepath.IsAbs(folder) {
		return fmt.Errorf("general.baseFolderTrash %q has to be an absolute path", folder)
	}
	others := []struct{ name, folder string }{
		{"general.baseFolderFiles", c.General.BaseFolderFiles},
		{"general.baseFolderRegistry", c.General.BaseFolderRegistry},
		{"general.baseFolderTemp", c.General.BaseFolderTemp},
		{"general.baseFolderDisks", c.disksFolder()},
	}
	for i, user := range c.Users {
		others = append(others, struct{ name, folder string }{
			fmt.Sprintf("users[%d].basefolder", i), user.Basefolder})
	}
	trash := comparablePath(folder)
	for _, other := range others {
		if other.folder == "" {
			continue
		}
		if overlaps(trash, comparablePath(other.folder)) {
			return fmt.Errorf("general.baseFolderTrash %q overlaps %s %q; "+
				"it has to be a folder of its own", folder, other.name, other.folder)
		}
	}
	return nil
}

// comparablePath is a folder as it is on disk, with the links resolved in as
// much of it as exists, so that two spellings of one folder compare equal even
// before it has been made.
func comparablePath(folder string) string {
	folder = filepath.Clean(folder)
	var missing []string
	for at := folder; ; {
		if resolved, err := filepath.EvalSymlinks(at); err == nil {
			return filepath.Join(append([]string{resolved}, missing...)...)
		}
		parent := filepath.Dir(at)
		if parent == at {
			return folder
		}
		missing = append([]string{filepath.Base(at)}, missing...)
		at = parent
	}
}

// overlaps reports whether one folder is, holds or lies inside the other.
func overlaps(a, b string) bool {
	inside := func(child, parent string) bool {
		rel, err := filepath.Rel(parent, child)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	return inside(a, b) || inside(b, a)
}

// SonosSpeaker reads one entry of http.services.sonosSpeakers: a host name or an
// address, with or without a port, which is 1400 where none is given. It
// returns host:port.
func SonosSpeaker(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	host, port := raw, "1400"
	if h, p, err := net.SplitHostPort(raw); err == nil {
		host, port = h, p
	} else if ip := net.ParseIP(strings.Trim(raw, "[]")); ip != nil {
		host = ip.String()
	}
	if host == "" || strings.ContainsAny(host, "/?#@ ") {
		return "", fmt.Errorf("%q is not a host or an address", raw)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("%q names no port", raw)
	}
	return net.JoinHostPort(host, port), nil
}

// HomeAssistantOrigin reads one entry of http.services.homeAssistantOrigins:
// an http or https origin, scheme, host and port where it is not the
// scheme's own, with no path. It is returned as a browser sends it in an
// Origin header, lower case and without a trailing slash.
func HomeAssistantOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("%q is not an origin such as https://ha.example.com:8123", raw)
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), nil
}

// ParseProxy reads one entry of http.main.trustedProxies: an address, or a CIDR
// range. A single address is returned as the range that holds only it, so the
// caller has one kind of thing to compare against.
func ParseProxy(entry string) (netip.Prefix, error) {
	trimmed := strings.TrimSpace(entry)
	if strings.Contains(trimmed, "/") {
		prefix, err := netip.ParsePrefix(trimmed)
		if err != nil {
			return netip.Prefix{}, err
		}
		return prefix.Masked(), nil
	}
	addr, err := netip.ParseAddr(trimmed)
	if err != nil {
		return netip.Prefix{}, err
	}
	addr = addr.Unmap().WithZone("")
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}

// validateFTP checks the FTP service, whose settings straddle [ftp] and [ftps].
// Everything but the two ports is shared, so it is checked whenever either
// listener is enabled.
func (c Config) validateFTP() error {
	if c.FTP.Enabled {
		if err := checkPort("ftp.port", c.FTP.Port); err != nil {
			return err
		}
	}
	if c.FTPS.Enabled {
		if err := checkPort("ftps.port", c.FTPS.Port); err != nil {
			return err
		}
		if err := checkPair("ftps.cert", c.FTPS.Cert, "ftps.key", c.FTPS.Key); err != nil {
			return err
		}
	}
	f := c.FTP
	if err := checkAddress("ftp.address", f.Address); err != nil {
		return err
	}
	if f.MaxConnections < 1 {
		return errors.New("ftp.maxConnections has to be at least 1")
	}
	// 0 would make every passive transfer fail: the wait for the data
	// connection would time out before the client could open it
	if f.DataTimeout < 1 {
		return errors.New("ftp.dataTimeout has to be at least 1")
	}
	if f.TransferIdleTimeout < 0 {
		return errors.New("ftp.transferIdleTimeout cannot be negative")
	}
	if err := checkPort("ftp.passiveMinPort", f.PassiveMinPort); err != nil {
		return err
	}
	if err := checkPort("ftp.passiveMaxPort", f.PassiveMaxPort); err != nil {
		return err
	}
	if f.PassiveMinPort > f.PassiveMaxPort {
		return fmt.Errorf("ftp.passiveMinPort %d is above ftp.passiveMaxPort %d",
			f.PassiveMinPort, f.PassiveMaxPort)
	}
	// 0 is the setting that leaves the source port to the system, so it is the
	// one value outside the port range that means something here
	if f.ActiveSourcePort != 0 {
		if err := checkPort("ftp.activeSourcePort", f.ActiveSourcePort); err != nil {
			return err
		}
	}
	// a PASV reply carries four octets and nothing else, so the address it
	// names has to be one that fits in them
	if f.PassiveAddress != "" {
		parsed := net.ParseIP(f.PassiveAddress)
		if parsed == nil || parsed.To4() == nil {
			return fmt.Errorf("ftp.passiveAddress %q is not an IPv4 address, "+
				"which is the only kind a PASV reply can name", f.PassiveAddress)
		}
	}
	if f.MaxCommandLength < 16 {
		return errors.New("ftp.maxCommandLength has to be at least 16")
	}
	return nil
}

func (s SFTP) validate() error {
	if err := checkPort("sftp.port", s.Port); err != nil {
		return err
	}
	if err := checkAddress("sftp.address", s.Address); err != nil {
		return err
	}
	if s.MaxConnections < 1 {
		return errors.New("sftp.maxConnections has to be at least 1")
	}
	// The key material is in this file, not in files it points at, so a broken
	// one is reported here rather than at the first start.
	if s.HostKey != "" {
		if _, err := Decode(KindSSHKey, s.HostKey); err != nil {
			return fmt.Errorf("sftp.hostkey: %w", err)
		}
	}
	return nil
}

func (t TFTP) validate() error {
	if err := checkPort("tftp.port", t.Port); err != nil {
		return err
	}
	if t.MaxConnections < 1 {
		return errors.New("tftp.maxConnections has to be at least 1")
	}
	if t.MaxConnectionsPerHost < 1 {
		return errors.New("tftp.maxConnectionsPerHost has to be at least 1")
	}
	if t.Timeout < 1 {
		return errors.New("tftp.timeout has to be at least 1")
	}
	if t.MaxTimeout < t.Timeout {
		return errors.New("tftp.maxTimeout has to be at least tftp.timeout")
	}
	if t.Retries < 0 {
		return errors.New("tftp.retries cannot be negative")
	}
	if t.MaxBlockSize < 8 || t.MaxBlockSize > 65464 {
		return fmt.Errorf("tftp.maxBlockSize %d is outside 8..65464", t.MaxBlockSize)
	}
	if t.MaxWindowSize < 1 {
		return errors.New("tftp.maxWindowSize has to be at least 1")
	}
	if t.MaxFileSize < 0 {
		return errors.New("tftp.maxFileSize cannot be negative")
	}
	return nil
}

// checkPair reports a certificate and private key that cannot be served. Both
// are decoded and matched against each other, so a truncated paste, a key put
// into the certificate field or a key belonging to another certificate is
// reported by -check and refused by the web interface, rather than stopping
// the listener at the next start.
func checkPair(certName, cert, keyName, key string) error {
	if (cert == "") != (key == "") {
		return fmt.Errorf("%s and %s have to be set together", certName, keyName)
	}
	if cert == "" {
		return nil
	}
	certPEM, err := DecodeCertificate(cert)
	if err != nil {
		return fmt.Errorf("%s: %w", certName, err)
	}
	keyPEM, err := DecodePrivateKey(key)
	if err != nil {
		return fmt.Errorf("%s: %w", keyName, err)
	}
	if _, err := tls.X509KeyPair(certPEM, keyPEM); err != nil {
		return fmt.Errorf("%s and %s: %w", certName, keyName, err)
	}
	return nil
}

// checkAddress reports an address that is not one this host could bind. An
// empty address is every interface, which is the default everywhere.
func checkAddress(name, address string) error {
	if address == "" {
		return nil
	}
	if net.ParseIP(address) == nil {
		return fmt.Errorf("%s %q is not an address", name, address)
	}
	return nil
}

func checkPort(name string, port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("%s %d is out of range", name, port)
	}
	return nil
}

// reservesFolder reports whether folder, a folder on disk, is the reserved
// folder at the top of general.baseFolderFiles or below it, where an account
// that saw it as its own could reach nothing at all.
func (c Config) reservesFolder(folder string) bool {
	root, err := vfs.New(c.General.BaseFolderFiles)
	if err != nil {
		return false
	}
	absolute, err := filepath.Abs(folder)
	return err == nil && root.Reserved(absolute)
}

func checkFolder(name, folder string) error {
	if folder == "" {
		return fmt.Errorf("%s is not set", name)
	}
	info, err := os.Stat(folder)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s %q is not a folder", name, folder)
	}
	return nil
}

func boolOr(value *bool, fallback bool) bool {
	if value == nil {
		return fallback
	}
	return *value
}
