package smb

import (
	"bytes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha512"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mailsvb/go-fs/internal/vfs"
)

const (
	capLargeMTU   = 0x00000004
	capEncryption = 0x00000040

	signingEnabled  = 1
	signingRequired = 2

	// securityMode is what this server says of signing: always.
	securityMode = signingEnabled | signingRequired

	contextPreauth    = 1
	contextEncryption = 2
)

// oldNegotiate answers the greeting of SMB 1, with which some clients begin to
// find out whether the server speaks something newer. One that lists nothing
// but SMB 1 is not served.
func (c *conn) oldNegotiate(message []byte) error {
	if c.negotiated || c.early || len(message) < 35 || message[4] != 0x72 {
		return errors.New("the client speaks SMB 1, which is not served")
	}
	if !bytes.Contains(message[35:], []byte("\x02SMB 2.???\x00")) {
		c.log.Info("smb client speaks nothing newer than SMB 1, which is not served", "address", addressOnly(c.remote))
		return errors.New("the client speaks SMB 1, which is not served")
	}
	c.early = true
	h := header{command: cmdNegotiate}
	if err := c.useID(h); err != nil {
		return err
	}
	c.log.Debug("smb <", "command", "negotiate", "version", 1)
	reply := outgoing{buf: make([]byte, prefix, prefix+256)}
	c.answer(&reply, &request{header: h, c: c}, statusSuccess, c.negotiateBody(dialectWildcard, nil))
	c.send(reply)
	return nil
}

func (c *conn) capabilities(dialect uint16) uint32 {
	caps := uint32(capLargeMTU)
	if (dialect == dialect300 || dialect == dialect302) && c.clientCaps&capEncryption != 0 {
		caps |= capEncryption
	}
	return caps
}

// negotiateBody is the answer to a negotiation, contexts being its negotiate
// contexts, for SMB 3.1.1.
func (c *conn) negotiateBody(dialect uint16, contexts [][]byte) []byte {
	token := spnegoOffer()
	b := u16(nil, 65)
	b = u16(b, securityMode)
	b = u16(b, dialect)
	b = u16(b, uint16(len(contexts)))
	b = append(b, c.server.guid[:]...)
	b = u32(b, c.capabilities(dialect))
	b = u32(b, maxTransfer)
	b = u32(b, maxTransfer)
	b = u32(b, maxTransfer)
	b = u64(b, filetime(time.Now()))
	b = u64(b, 0)
	b = u16(b, headerSize+64)
	b = u16(b, uint16(len(token)))
	b = u32(b, 0)
	b = append(b, token...)
	if len(contexts) > 0 {
		b = pad(b, 8)
		le.PutUint32(b[60:], uint32(headerSize+len(b)))
		for i, context := range contexts {
			if i > 0 {
				b = pad(b, 8)
			}
			b = append(b, context...)
		}
	}
	return b
}

// negotiate settles the dialect and, for SMB 3.1.1, the cipher.
func (c *conn) negotiate(r *request) (status, []byte) {
	if c.negotiated {
		// it is done once for a connection, so this is an attempt to change
		// what was agreed on
		c.end()
		return statusInvalidParameter, nil
	}
	count := int(le.Uint16(r.body[2:]))
	list, ok := part(r.msg, headerSize+36, uint32(2*count))
	if !ok || count == 0 {
		return statusInvalidParameter, nil
	}
	c.clientMode = le.Uint16(r.body[4:])
	c.clientCaps = le.Uint32(r.body[8:])
	copy(c.clientGUID[:], r.body[12:28])
	c.clientDialects = nil
	for i := range count {
		c.clientDialects = append(c.clientDialects, le.Uint16(list[2*i:]))
	}

	required := c.server.settings().cfg.RequireEncryption
	speaks := []uint16{dialect311, dialect302, dialect300}
	if !required {
		speaks = append(speaks, dialect210)
	}
	at := slices.IndexFunc(speaks, func(d uint16) bool { return slices.Contains(c.clientDialects, d) })
	if at < 0 {
		c.log.Info("smb client has no version in common", "address", addressOnly(c.remote),
			"clientOffers", versions(c.clientDialects), "requireEncryption", required)
		return statusNotSupported, nil
	}
	c.dialect = speaks[at]

	var contexts [][]byte
	switch c.dialect {
	case dialect311:
		state := c.readContexts(r)
		if state != statusSuccess {
			return state, nil
		}
		salt := make([]byte, 32)
		rand.Read(salt)
		contexts = append(contexts, negotiateContext(contextPreauth, append([]byte{1, 0, 32, 0, 1, 0}, salt...)))
		if c.clientEncrypts {
			contexts = append(contexts, negotiateContext(contextEncryption, u16([]byte{1, 0}, c.cipher)))
		}
	case dialect300, dialect302:
		if c.clientCaps&capEncryption != 0 {
			c.cipher = cipherAES128CCM
		}
	}
	c.negotiated = true
	c.log.Debug("smb negotiated", "version", versionName(c.dialect), "cipher", cipherName(c.cipher),
		"clientOffers", versions(c.clientDialects))

	return statusSuccess, c.negotiateBody(c.dialect, contexts)
}

func negotiateContext(kind uint16, data []byte) []byte {
	b := u16(nil, kind)
	b = u16(b, uint16(len(data)))
	b = u32(b, 0)
	return append(b, data...)
}

// readContexts reads the negotiate contexts of SMB 3.1.1.
func (c *conn) readContexts(r *request) status {
	offset, count := le.Uint32(r.body[28:]), int(le.Uint16(r.body[32:]))
	if uint64(offset) > uint64(len(r.msg)) {
		return statusInvalidParameter
	}
	rest := r.msg[offset:]
	hashes := false
	for range count {
		if len(rest) < 8 {
			return statusInvalidParameter
		}
		kind, size := le.Uint16(rest), int(le.Uint16(rest[2:]))
		if 8+size > len(rest) {
			return statusInvalidParameter
		}
		data := rest[8 : 8+size]
		switch kind {
		case contextPreauth:
			if size < 4 || 4+2*int(le.Uint16(data)) > size {
				return statusInvalidParameter
			}
			for i := range int(le.Uint16(data)) {
				hashes = hashes || le.Uint16(data[4+2*i:]) == 1
			}
		case contextEncryption:
			if size < 2 || 2+2*int(le.Uint16(data)) > size {
				return statusInvalidParameter
			}
			var offered []uint16
			for i := range int(le.Uint16(data)) {
				offered = append(offered, le.Uint16(data[2+2*i:]))
			}
			c.clientEncrypts = true
			for _, candidate := range preferredCiphers {
				if slices.Contains(offered, candidate) {
					c.cipher = candidate
					break
				}
			}
		}
		rest = rest[min(len(rest), (8+size+7)&^7):]
	}
	if !hashes {
		return statusInvalidParameter
	}
	return statusSuccess
}

// extend adds a message to the hash of a negotiation.
func extend(hash [64]byte, message []byte) [64]byte {
	h := sha512.New()
	h.Write(hash[:])
	h.Write(message)
	return [64]byte(h.Sum(nil))
}

func versionName(dialect uint16) string {
	switch dialect {
	case 0x0202:
		return "2.0.2"
	case dialect210:
		return "2.1"
	case dialect300:
		return "3.0"
	case dialect302:
		return "3.0.2"
	case dialect311:
		return "3.1.1"
	}
	return hex32(uint32(dialect))[6:]
}

func versions(dialects []uint16) string {
	names := make([]string, len(dialects))
	for i, dialect := range dialects {
		names[i] = versionName(dialect)
	}
	return strings.Join(names, ",")
}

// session is a login and what it has open.
type session struct {
	id   uint64
	conn *conn
	log  *slog.Logger
	user string
	// established says that the login has succeeded.
	established bool
	login       *login
	preauth     [64]byte

	sign signer
	// seal encrypts what is sent and open decrypts what comes in; encrypt
	// says that nothing goes unencrypted.
	seal, open cipher.AEAD
	nonce      atomic.Uint64
	encrypt    bool

	trees    map[uint32]*tree
	nextTree uint32
	files    map[uint64]*open
	nextFile uint64
	began    time.Time
	// gone says that the session has ended, for what still answers for it.
	gone atomic.Bool
}

// tree is a share a session is connected to.
type tree struct {
	id   uint32
	name string
	// pipe says that it is IPC$, which has the list of shares and no files.
	pipe bool
	root *vfs.Root
	// folder is the path of the share in the served folder, "" when it is
	// not in it.
	folder string
	// grant is what the account may do, as of the request at hand.
	grant *grant
}

// sessionSetup takes a login one message further.
func (c *conn) sessionSetup(r *request) (status, []byte) {
	const flagBinding = 1
	if r.body[2]&flagBinding != 0 {
		// a second connection for a session, which was not offered
		return statusRequestNotAccepted, nil
	}
	token, ok := part(r.msg, uint32(le.Uint16(r.body[12:])), uint32(le.Uint16(r.body[14:])))
	if !ok || len(token) == 0 {
		return statusInvalidParameter, nil
	}
	previous := le.Uint64(r.body[16:])

	sess := r.sess
	if sess == nil {
		if r.sessionID != 0 {
			return statusUserSessionDeleted, nil
		}
		if len(c.sessions) >= 64 {
			return statusInsufficientResources, nil
		}
		sess = &session{conn: c, log: c.log, trees: make(map[uint32]*tree), files: make(map[uint64]*open),
			nextTree: 1, nextFile: 1, preauth: c.preauth}
		c.server.addSession(sess)
		c.sessions[sess.id] = sess
		r.sess = sess
	} else if sess.established && !r.encrypted && r.flags&flagSigned == 0 {
		return statusAccessDenied, nil
	}
	if sess.login == nil {
		sess.login = &login{}
	}
	again := sess.established
	if !again && c.dialect == dialect311 {
		sess.preauth = extend(sess.preauth, r.msg)
	}

	answer, done, user, err := sess.login.step(token, c.server.name, c.server.password)
	if err != nil {
		if !again {
			c.server.dropSession(sess)
			delete(c.sessions, sess.id)
		}
		sess.login = nil
		c.log.Debug("smb authentication", "user", user, "success", false, "reason", err)
		// the same record the other servers write for a refused password; a
		// client that logs in without a name looks for a guest account
		if user != "" {
			c.log.Info("smb login refused", "user", user, "address", addressOnly(c.remote))
			if delay := c.server.settings().cfg.LoginFailureDelay; delay > 0 {
				select {
				case <-time.After(time.Duration(delay) * time.Second):
				case <-c.ended:
				}
			}
		}
		return statusLogonFailure, nil
	}

	if done == nil {
		return statusMoreProcessingRequired, sessionBody(0, answer)
	}
	sess.login = nil
	if again {
		// a client proves itself again before its ticket runs out; the
		// session goes on as it was, for the account it belongs to
		if done.user != sess.user {
			return statusAccessDenied, nil
		}
		return statusSuccess, sessionBody(sess.flags(), answer)
	}

	if err := c.keys(sess, done.key); err != nil {
		c.log.Error("smb cannot make the keys of the session", "error", err)
		return statusUnsuccessful, nil
	}
	if c.server.settings().cfg.RequireEncryption {
		if sess.seal == nil {
			c.server.dropSession(sess)
			delete(c.sessions, sess.id)
			r.sess = nil
			c.log.Info("smb login refused, the client does not encrypt", "user", done.user, "address", addressOnly(c.remote))
			return statusAccessDenied, nil
		}
		sess.encrypt = true
	}
	// another connection may ask whose it is
	c.server.mu.Lock()
	sess.user = done.user
	c.server.mu.Unlock()
	sess.log = c.log.With("user", done.user)
	sess.established = true
	sess.began = time.Now()
	c.loggedIn.Store(true)
	if previous != 0 && previous != sess.id {
		c.server.supersede(previous, sess)
	}
	sess.log.Info("smb login", "address", addressOnly(c.remote), "version", versionName(c.dialect),
		"cipher", cipherName(sess.cipherID()), "total", c.server.Connections())
	return statusSuccess, sessionBody(sess.flags(), answer)
}

func (s *session) flags() uint16 {
	if s.encrypt {
		return 4
	}
	return 0
}

// cipherID is the cipher the session uses for everything, 0 when it leaves
// that to its client.
func (s *session) cipherID() uint16 {
	if s.encrypt {
		return s.conn.cipher
	}
	return 0
}

func sessionBody(flags uint16, token []byte) []byte {
	b := u16(nil, 9)
	b = u16(b, flags)
	b = u16(b, headerSize+8)
	b = u16(b, uint16(len(token)))
	return append(b, token...)
}

// keys makes the keys of a session out of the one the login gave.
func (c *conn) keys(sess *session, key []byte) error {
	if c.dialect == dialect210 {
		sess.sign = hmacSigner{key}
		return nil
	}
	signLabel, inLabel, outLabel := "SMB2AESCMAC\x00", "SMB2AESCCM\x00", "SMB2AESCCM\x00"
	signContext, inContext, outContext := []byte("SmbSign\x00"), []byte("ServerIn \x00"), []byte("ServerOut\x00")
	if c.dialect == dialect311 {
		signLabel, inLabel, outLabel = "SMBSigningKey\x00", "SMBC2SCipherKey\x00", "SMBS2CCipherKey\x00"
		signContext, inContext, outContext = sess.preauth[:], sess.preauth[:], sess.preauth[:]
	}
	sign, err := newCMAC(deriveKey(key, signLabel, signContext, 128))
	if err != nil {
		return err
	}
	if c.cipher != 0 {
		bits := keyBits(c.cipher)
		if sess.open, err = newAEAD(c.cipher, deriveKey(key, inLabel, inContext, bits)); err != nil {
			return err
		}
		if sess.seal, err = newAEAD(c.cipher, deriveKey(key, outLabel, outContext, bits)); err != nil {
			return err
		}
	}
	sess.sign = sign
	return nil
}

// close gives back what a session holds.
func (s *session) close(why string) {
	if s.gone.Swap(true) {
		return
	}
	for _, file := range s.files {
		s.closeOpen(file)
	}
	s.conn.server.dropSession(s)
	if s.established {
		s.log.Info("smb logoff", "address", addressOnly(s.conn.remote), "reason", why,
			"duration", time.Since(s.began).Round(time.Millisecond))
	}
}

func (s *session) closeTree(t *tree) {
	for _, file := range s.files {
		if file.tree == t {
			s.closeOpen(file)
		}
	}
	delete(s.trees, t.id)
	s.log.Debug("smb share disconnected", "share", t.name)
}

const (
	shareDisk = 1
	sharePipe = 2
	// noOfflineCopies tells Windows not to keep copies of the files.
	noOfflineCopies = 0x30
)

// treeConnect connects a session to a share.
func (r *request) treeConnect() (status, []byte) {
	sent, ok := part(r.msg, uint32(le.Uint16(r.body[4:])), uint32(le.Uint16(r.body[6:])))
	if !ok {
		return statusInvalidParameter, nil
	}
	full := decodeText(sent)
	name := full[strings.LastIndex(full, `\`)+1:]
	if len(r.sess.trees) >= 256 {
		return statusInsufficientResources, nil
	}
	t := &tree{name: name}
	kind, flags, access := byte(shareDisk), uint32(noOfflineCopies), uint32(0)
	if strings.EqualFold(name, "IPC$") {
		t.pipe = true
		kind, flags, access = sharePipe, 0, accessPipe
	} else {
		granted := r.c.server.grant(r.sess.user, name)
		if granted == nil {
			// whether there is a share the account may not see is not said
			r.log.Info("smb share refused", "share", name)
			return statusBadNetworkName, nil
		}
		root, err := granted.root()
		if err != nil {
			r.log.Info("smb share refused, its folder is not there", "share", name, "error", err)
			return statusBadNetworkName, nil
		}
		t.name, t.root, t.folder, t.grant = granted.share, root, granted.folder, granted
		access = granted.folderAccess()
		r.log.Info("smb share connected", "share", t.name, "readOnly", granted.readOnly)
	}
	t.id = r.sess.nextTree
	r.sess.nextTree++
	r.sess.trees[t.id] = t
	r.treeID = t.id
	r.chain.treeID = t.id

	b := append(u16(nil, 16), kind, 0)
	b = u32(b, flags)
	b = u32(b, 0)
	return statusSuccess, u32(b, access)
}

// refresh looks up what the account may do on the share as it is configured
// now. A right that was taken away is gone with the next request, and so is
// the share when the account is.
func (r *request) refresh() status {
	if r.tree.pipe {
		return statusSuccess
	}
	granted := r.c.server.grant(r.sess.user, r.tree.name)
	if granted == nil || granted.folder != r.tree.folder {
		// what is open can still be closed
		if r.command == cmdClose {
			return statusSuccess
		}
		r.log.Info("smb share is no longer there for the account, refusing the request", "share", r.tree.name)
		return statusNetworkNameDeleted
	}
	r.tree.grant = granted
	return statusSuccess
}
