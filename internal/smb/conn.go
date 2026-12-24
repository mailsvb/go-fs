package smb

import (
	"context"
	"crypto/cipher"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// maxTransfer is the most bytes one read, one write or one listing may
	// carry.
	maxTransfer = 1 << 20
	// maxMessage is the longest message taken from a client that has logged
	// in: a write of that size, with room for its headers.
	maxMessage = maxTransfer + 64<<10
	// maxEarlyMessage is the longest one taken from a client that has not.
	maxEarlyMessage = 64 << 10
	// maxCredits is how many requests a client may have sent without an
	// answer, one of 64 KB counting for one.
	maxCredits = 512
	// maxCompound is how many requests one message may hold.
	maxCompound = 64
	// writeTimeout is how long a client may leave an answer unread.
	writeTimeout = 60 * time.Second

	// prefix is the room in front of a response, for the length of the
	// message and the header of an encrypted one.
	prefix = 4 + transformSize
)

// conn is one connection. Its requests are handled one after the other, by
// the goroutine that reads them; the answers are signed, encrypted and sent by
// another. What takes its time, waiting for a change or for a lock, answers
// later, from a goroutine of its own.
type conn struct {
	server *Server
	raw    net.Conn
	log    *slog.Logger
	remote string
	opened time.Time
	// done is closed once everything the connection held is given back.
	done chan struct{}
	// ended is closed when the connection takes no more answers.
	ended    chan struct{}
	endOnce  sync.Once
	out      chan outgoing
	loggedIn atomic.Bool
	// lastSeen is when the client last sent something, and openFiles how
	// many files it has open, by which an idle connection is told.
	lastSeen  atomic.Int64
	openFiles atomic.Int64

	// what the negotiation settled; only the reading goroutine uses these
	negotiated     bool
	dialect        uint16
	cipher         uint16
	clientEncrypts bool
	clientCaps     uint32
	clientGUID     [16]byte
	clientMode     uint16
	clientDialects []uint16
	preauth        [64]byte
	early          bool

	sessions map[uint64]*session

	// ids are the message numbers the client may still use, up to next.
	idMu sync.Mutex
	ids  map[uint64]struct{}
	next uint64

	asyncMu   sync.Mutex
	asyncNext uint64
	async     map[uint64]*asyncOp
}

// asyncOp is a request that is answered later.
type asyncOp struct {
	id        uint64
	messageID uint64
	sessionID uint64
	cancel    context.CancelCauseFunc
}

// outgoing is a message to send: the responses in it, which are signed one by
// one, or encrypted as one.
type outgoing struct {
	// buf holds prefix bytes in front of the first response.
	buf []byte
	// starts are the offsets of the responses in buf.
	starts []int
	// sign and seal are what the message is signed or encrypted with, taken
	// from the session when the answer was made.
	sign signer
	seal cipher.AEAD
	sess *session
}

func newConn(s *Server, raw net.Conn) *conn {
	remote := raw.RemoteAddr().String()
	c := &conn{
		server: s, raw: raw, remote: remote, opened: time.Now(),
		log:       s.log.With("client", remote),
		done:      make(chan struct{}),
		ended:     make(chan struct{}),
		out:       make(chan outgoing, 16),
		sessions:  make(map[uint64]*session),
		ids:       map[uint64]struct{}{0: {}},
		next:      1,
		async:     make(map[uint64]*asyncOp),
		asyncNext: 1,
	}
	c.lastSeen.Store(time.Now().UnixNano())
	return c
}

func (c *conn) end() { c.endOnce.Do(func() { close(c.ended); _ = c.raw.Close() }) }

// serve reads requests until the connection ends.
func (c *conn) serve() {
	c.log.Debug("smb connection established", "total", c.server.Connections())
	var writer sync.WaitGroup
	writer.Add(1)
	go func() {
		defer writer.Done()
		c.write()
	}()

	grace := time.AfterFunc(loginGrace, func() {
		if !c.loggedIn.Load() {
			c.log.Info("smb login timed out", "address", addressOnly(c.remote), "loginGraceTime", loginGrace.Seconds())
			c.end()
		}
	})
	idle := make(chan struct{})
	go c.watchIdle(idle)

	err := c.read()

	grace.Stop()
	close(idle)
	c.end()
	c.asyncMu.Lock()
	for _, op := range c.async {
		op.cancel(errConnectionEnded)
	}
	c.asyncMu.Unlock()
	writer.Wait()
	for _, sess := range c.sessions {
		sess.close("the connection ended")
	}
	close(c.done)
	if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
		c.log.Debug("smb connection closed", "error", err)
		return
	}
	c.log.Debug("smb connection closed")
}

var errConnectionEnded = errors.New("the connection ended")

// watchIdle closes the connection once its client has asked for nothing for
// idleTimeout. One that has a file open stays: a client takes up a connection
// again by itself, but not a file it was in the middle of.
func (c *conn) watchIdle(stop <-chan struct{}) {
	for {
		timeout := time.Duration(c.server.settings().cfg.IdleTimeout) * time.Second
		wait := 30 * time.Second
		if timeout > 0 {
			idle := time.Since(time.Unix(0, c.lastSeen.Load()))
			if idle >= timeout && c.openFiles.Load() == 0 {
				c.log.Info("smb connection idle, closing it", "idleTimeout", timeout.Seconds())
				c.end()
				return
			}
			wait = min(wait, max(timeout-idle, time.Second))
		}
		select {
		case <-stop:
			return
		case <-time.After(wait):
		}
	}
}

// read takes the messages off the connection and has them handled, until it
// ends, and returns why.
func (c *conn) read() error {
	var length [4]byte
	for {
		if _, err := io.ReadFull(c.raw, length[:]); err != nil {
			return err
		}
		size := int(binary.BigEndian.Uint32(length[:]))
		limit := maxEarlyMessage
		if c.loggedIn.Load() {
			limit = maxMessage
		}
		// a message of another type than 0 is of NetBIOS, and too long as well
		if size > limit {
			return errors.New("the client sent a message that is too long")
		}
		if size == 0 {
			continue
		}
		// with room for the tag that opening an encrypted one puts behind it
		message := make([]byte, size, size+16)
		if _, err := io.ReadFull(c.raw, message); err != nil {
			return err
		}
		c.lastSeen.Store(time.Now().UnixNano())
		if err := c.receive(message); err != nil {
			return err
		}
	}
}

// receive handles one message: it is decrypted when it is encrypted, and holds
// one request or several.
func (c *conn) receive(message []byte) error {
	if len(message) < 4 {
		return errors.New("the client sent a message that is too short")
	}
	switch string(message[:4]) {
	case "\xffSMB":
		return c.oldNegotiate(message)
	case "\xfeSMB":
		return c.process(message, nil)
	case "\xfdSMB":
		sess, plain, err := c.decrypt(message)
		if err != nil {
			return err
		}
		return c.process(plain, sess)
	}
	return errors.New("the client does not speak SMB")
}

var errTampered = errors.New("a message failed its check, closing the connection")

// decrypt opens an encrypted message, in place.
func (c *conn) decrypt(message []byte) (*session, []byte, error) {
	if len(message) < transformSize || le.Uint16(message[42:]) != 1 {
		return nil, nil, errTampered
	}
	sess := c.sessions[le.Uint64(message[44:])]
	if sess == nil || sess.open == nil {
		return nil, nil, errTampered
	}
	body := message[transformSize:]
	if int(le.Uint32(message[36:])) != len(body) {
		return nil, nil, errTampered
	}
	nonce := message[20 : 20+sess.open.NonceSize()]
	plain, err := sess.open.Open(body[:0], nonce, append(body, message[4:20]...), message[20:transformSize])
	if err != nil {
		return nil, nil, errTampered
	}
	if len(plain) < 4 || string(plain[:4]) != "\xfeSMB" {
		return nil, nil, errTampered
	}
	return sess, plain, nil
}

// request is one request on its way through its handler.
type request struct {
	header
	c *conn
	// msg is the request from its header on, which the offsets in it count
	// from, and body what follows the header.
	msg  []byte
	body []byte
	sess *session
	tree *tree
	log  *slog.Logger
	// encrypted says that the request came encrypted, and with it goes the
	// answer.
	encrypted bool
	chain     *chain
	// later is set by a handler that answers from another goroutine.
	later func(op *asyncOp, ctx context.Context)
	// errorData goes with a status that carries some.
	errorData []byte
	// after runs once the answer is on its way.
	after func()
}

// chain is what related requests of one message hand on to the next.
type chain struct {
	sess   *session
	treeID uint32
	file   fileID
	has    bool
	failed status
}

// process handles the requests of one message. sess is the session it was
// encrypted by, nil when it was not.
func (c *conn) process(message []byte, sess *session) error {
	reply := outgoing{buf: make([]byte, prefix, prefix+256)}
	if sess != nil {
		reply.sess, reply.seal = sess, sess.seal
	}
	var ch chain
	var after []func()
	for count := 0; ; count++ {
		h, ok := parseHeader(message)
		if !ok || h.flags&flagResponse != 0 || count == maxCompound {
			return errors.New("the client sent a malformed request")
		}
		one := message
		if h.next != 0 {
			if h.next%8 != 0 || h.next < headerSize || int(h.next) > len(message)-headerSize {
				return errors.New("the client sent a malformed request")
			}
			one, message = message[:h.next:h.next], message[h.next:]
		}
		r := &request{header: h, c: c, msg: one, body: one[headerSize:], encrypted: sess != nil, chain: &ch, log: c.log}

		if h.command == cmdCancel {
			// it is not answered, and has the number of what it is about
			if err := c.checkSession(r, sess); err == nil {
				c.cancel(r)
			}
		} else {
			if err := c.useID(h); err != nil {
				return err
			}
			if err := c.checkSession(r, sess); err != nil {
				return err
			}
			started := time.Now()
			r.trace()
			state, body := c.dispatch(r)
			r.traced(state, started)
			c.answer(&reply, r, state, body)
			c.hash(r, state, reply.buf[reply.starts[len(reply.starts)-1]:])
			if r.after != nil {
				after = append(after, r.after)
			}
		}
		if h.next == 0 {
			break
		}
	}
	if len(reply.starts) > 0 {
		c.send(reply)
	}
	for _, f := range after {
		f()
	}
	return nil
}

// hash adds the messages of a negotiation and of a login to what the keys of
// SMB 3.1.1 are made from, as they are sent, so that nobody can have changed
// them on the way.
func (c *conn) hash(r *request, state status, answer []byte) {
	switch {
	case c.dialect != dialect311:
	case r.command == cmdNegotiate && state == statusSuccess:
		c.preauth = extend(extend(c.preauth, r.msg), answer)
	case r.command == cmdSessionSetup && state == statusMoreProcessingRequired && !r.sess.established:
		r.sess.preauth = extend(r.sess.preauth, answer)
	}
}

// useID takes the message numbers of a request out of those the client may
// use. A number is good for one request only, which is what keeps one that was
// recorded from being sent again.
func (c *conn) useID(h header) error {
	c.idMu.Lock()
	defer c.idMu.Unlock()
	charge := uint64(max(h.charge, 1))
	if charge > maxCredits {
		return errors.New("the client sent a request it had no credits for")
	}
	for id := h.messageID; id < h.messageID+charge; id++ {
		if _, ok := c.ids[id]; !ok {
			return errors.New("the client used a message number it was not given")
		}
		delete(c.ids, id)
	}
	return nil
}

// credits grants a client what it asks for, as far as there is room.
func (c *conn) credits(asked uint16) uint16 {
	c.idMu.Lock()
	defer c.idMu.Unlock()
	granted := min(int(max(asked, 1)), maxCredits-len(c.ids))
	for range granted {
		c.ids[c.next] = struct{}{}
		c.next++
	}
	return uint16(granted)
}

// checkSession finds the session of a request and checks its signature. A
// request that fails the check ends the connection; what is wrong with one
// that is merely out of order is for dispatch to say.
func (c *conn) checkSession(r *request, encryptedBy *session) error {
	id := r.sessionID
	if r.flags&flagRelated != 0 && r.chain.sess != nil {
		r.sess = r.chain.sess
	} else {
		r.sess = c.sessions[id]
	}
	if encryptedBy != nil {
		if r.sess != encryptedBy {
			return errTampered
		}
		r.log = r.sess.log
		return nil
	}
	if r.sess == nil || r.sess.sign == nil {
		return nil
	}
	if r.flags&flagSigned == 0 {
		// told apart in dispatch, which refuses it
		return nil
	}
	if !verify(r.sess.sign, r.msg) {
		return errTampered
	}
	r.log = r.sess.log
	return nil
}

func verify(s signer, msg []byte) bool {
	var none [16]byte
	tag := s.sum(msg[:48], none[:], msg[headerSize:])
	return subtle.ConstantTimeCompare(tag[:], msg[48:64]) == 1
}

// dispatch hands a request to its handler. It returns the status and the body
// to answer with; without a body, the answer is that of an error.
func (c *conn) dispatch(r *request) (status, []byte) {
	if !checkBody(r.command, r.body) {
		return statusInvalidParameter, nil
	}
	if r.command == cmdNegotiate {
		return c.negotiate(r)
	}
	if !c.negotiated {
		return statusInvalidParameter, nil
	}
	if r.command == cmdSessionSetup {
		return c.sessionSetup(r)
	}
	if r.command == cmdEcho && r.sessionID == 0 && r.sess == nil {
		return statusSuccess, []byte{4, 0, 0, 0}
	}
	if r.sess == nil || !r.sess.established {
		return statusUserSessionDeleted, nil
	}
	if !r.encrypted && (r.flags&flagSigned == 0 || r.sess.encrypt) {
		return statusAccessDenied, nil
	}
	if r.flags&flagRelated != 0 {
		if r.chain.sess == nil {
			return statusInvalidParameter, nil
		}
		r.treeID = r.chain.treeID
		if r.chain.failed != 0 {
			return r.chain.failed, nil
		}
	} else {
		*r.chain = chain{}
	}
	r.chain.sess, r.chain.treeID = r.sess, r.treeID

	switch r.command {
	case cmdLogoff:
		r.sess.close("logged off")
		delete(c.sessions, r.sess.id)
		return statusSuccess, []byte{4, 0, 0, 0}
	case cmdEcho:
		return statusSuccess, []byte{4, 0, 0, 0}
	case cmdTreeConnect:
		return r.treeConnect()
	}

	r.tree = r.sess.trees[r.treeID]
	if r.tree == nil {
		return statusNetworkNameDeleted, nil
	}
	if r.command == cmdTreeDisconnect {
		r.sess.closeTree(r.tree)
		return statusSuccess, []byte{4, 0, 0, 0}
	}
	if state := r.refresh(); state != statusSuccess {
		return state, nil
	}
	state, body := r.file()
	if body == nil && state>>30 == 3 && r.command == cmdCreate {
		// what follows is about the file that was not opened
		r.chain.failed = state
	}
	return state, body
}

// file handles the requests about a file.
func (r *request) file() (status, []byte) {
	switch r.command {
	case cmdCreate:
		return r.create()
	case cmdClose:
		return r.closeFile()
	case cmdFlush:
		return r.flush()
	case cmdRead:
		return r.read()
	case cmdWrite:
		return r.write()
	case cmdLock:
		return r.lock()
	case cmdIoctl:
		return r.ioctl()
	case cmdQueryDirectory:
		return r.queryDirectory()
	case cmdChangeNotify:
		return r.changeNotify()
	case cmdQueryInfo:
		return r.queryInfo()
	case cmdSetInfo:
		return r.setInfo()
	}
	// nothing is granted that a client could give back with an oplock break
	return statusInvalidParameter, nil
}

// answer appends the response to a request to the message.
func (c *conn) answer(reply *outgoing, r *request, state status, body []byte) {
	if len(reply.starts) > 0 {
		last := reply.starts[len(reply.starts)-1]
		reply.buf = append(reply.buf, make([]byte, -(len(reply.buf)-prefix)&7)...)
		le.PutUint32(reply.buf[last+20:], uint32(len(reply.buf)-last))
	}
	reply.starts = append(reply.starts, len(reply.buf))

	var op *asyncOp
	if r.later != nil {
		op = c.startLater(r)
		state, body = statusPending, nil
	}
	var sessionID uint64
	if r.sess != nil {
		sessionID = r.sess.id
		if r.sess.established {
			reply.sign = r.sess.sign
		}
	} else {
		sessionID = r.sessionID
	}
	flags := uint32(flagResponse) | r.flags&flagRelated
	// with room for the tag of an encrypted message behind it
	reply.buf = slices.Grow(reply.buf, headerSize+len(body)+len(r.errorData)+16+16)
	reply.buf = appendHeader(reply.buf, r.header, state, flags, c.credits(r.credits), op, r.treeID, sessionID)
	reply.buf = appendBody(reply.buf, body, r.errorData)
}

func appendHeader(b []byte, h header, state status, flags uint32, credits uint16, op *asyncOp, treeID uint32, sessionID uint64) []byte {
	b = append(b, "\xfeSMB"...)
	b = u16(b, headerSize)
	b = u16(b, h.charge)
	b = u32(b, uint32(state))
	b = u16(b, h.command)
	b = u16(b, credits)
	if op != nil {
		flags |= flagAsync
	}
	b = u32(b, flags)
	b = u32(b, 0)
	b = u64(b, h.messageID)
	if op != nil {
		b = u64(b, op.id)
	} else {
		b = u32(b, 0)
		b = u32(b, treeID)
	}
	b = u64(b, sessionID)
	return zeros(b, 16)
}

// appendBody appends the body of a response, or that of an error when there
// is none.
func appendBody(b, body, errorData []byte) []byte {
	if body != nil {
		return append(b, body...)
	}
	b = append(b, 9, 0, 0, 0)
	b = u32(b, uint32(len(errorData)))
	if len(errorData) == 0 {
		return append(b, 0)
	}
	return append(b, errorData...)
}

// startLater has the rest of a request run in a goroutine of its own.
func (c *conn) startLater(r *request) *asyncOp {
	ctx, cancel := context.WithCancelCause(context.Background())
	c.asyncMu.Lock()
	op := &asyncOp{id: c.asyncNext, messageID: r.messageID, sessionID: r.sess.id, cancel: cancel}
	c.asyncNext++
	c.async[op.id] = op
	c.asyncMu.Unlock()
	later := r.later
	// not before the answer that says so is on its way
	r.after = func() { go later(op, ctx) }
	return op
}

// finish answers a request that startLater put off.
func (c *conn) finish(r *request, op *asyncOp, state status, body []byte) {
	c.asyncMu.Lock()
	delete(c.async, op.id)
	c.asyncMu.Unlock()
	op.cancel(nil)
	if r.sess.gone.Load() {
		return
	}
	r.log.Debug("smb >", "command", commandName(r.command), "message", r.messageID, "status", state.String(), "async", true)
	reply := outgoing{buf: make([]byte, prefix, prefix+256), starts: []int{prefix}, sign: r.sess.sign}
	if r.encrypted {
		reply.sess, reply.seal = r.sess, r.sess.seal
	}
	// the credits were granted by the first answer
	reply.buf = appendHeader(reply.buf, r.header, state, flagResponse, 0, op, 0, r.sess.id)
	reply.buf = appendBody(reply.buf, body, nil)
	c.send(reply)
}

var errCancelled = errors.New("the client gave the request up")

// cancel gives up a request that is waiting.
func (c *conn) cancel(r *request) {
	c.asyncMu.Lock()
	defer c.asyncMu.Unlock()
	if r.sess == nil {
		return
	}
	for id, op := range c.async {
		if op.sessionID != r.sess.id {
			continue
		}
		if r.flags&flagAsync != 0 && id == r.asyncID || r.flags&flagAsync == 0 && op.messageID == r.messageID {
			op.cancel(errCancelled)
			return
		}
	}
}

func (c *conn) send(message outgoing) {
	select {
	case c.out <- message:
	case <-c.ended:
	}
}

// write signs, encrypts and sends the answers.
func (c *conn) write() {
	for {
		select {
		case <-c.ended:
			return
		case message := <-c.out:
			wire := message.wire()
			_ = c.raw.SetWriteDeadline(time.Now().Add(writeTimeout))
			if _, err := c.raw.Write(wire); err != nil {
				c.log.Debug("smb send failed", "error", err)
				c.end()
				return
			}
		}
	}
}

// seal makes a message what goes over the wire.
func (m *outgoing) wire() []byte {
	if m.seal != nil {
		head := m.buf[4:prefix]
		copy(head, "\xfdSMB")
		var nonce [16]byte
		// a number that never comes twice under one key
		le.PutUint64(nonce[:], m.sess.nonce.Add(1))
		copy(head[20:36], nonce[:])
		le.PutUint32(head[36:], uint32(len(m.buf)-prefix))
		le.PutUint16(head[42:], 1)
		le.PutUint64(head[44:], m.sess.id)
		plain := m.buf[prefix:]
		sealed := m.seal.Seal(plain[:0], nonce[:m.seal.NonceSize()], plain, head[20:])
		size := len(sealed) - 16
		// it may have been moved to have room for its tag
		if &sealed[0] != &plain[0] {
			copy(plain, sealed[:size])
		}
		copy(head[4:20], sealed[size:])
		binary.BigEndian.PutUint32(m.buf, uint32(len(m.buf)-4))
		return m.buf
	}
	if m.sign != nil {
		for i, start := range m.starts {
			end := len(m.buf)
			if i+1 < len(m.starts) {
				end = m.starts[i+1]
			}
			one := m.buf[start:end]
			le.PutUint32(one[16:], le.Uint32(one[16:])|flagSigned)
			tag := m.sign.sum(one)
			copy(one[48:64], tag[:])
		}
	}
	wire := m.buf[transformSize:]
	binary.BigEndian.PutUint32(wire, uint32(len(wire)-4))
	return wire
}

// trace is the protocol trace, one line for each request and one for how it
// ended, as the other servers write them.
func (r *request) trace() {
	if !r.log.Enabled(context.Background(), slog.LevelDebug) {
		return
	}
	r.log.Debug("smb <", "command", commandName(r.command), "message", r.messageID, "tree", r.treeID,
		"bytes", len(r.msg), "encrypted", r.encrypted)
}

func (r *request) traced(state status, started time.Time) {
	if r.later != nil {
		state = statusPending
	}
	r.log.Debug("smb >", "command", commandName(r.command), "message", r.messageID,
		"status", state.String(), "took", time.Since(started).Round(time.Microsecond))
}
