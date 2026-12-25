package smb

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"syscall"
	"time"
)

var le = binary.LittleEndian

// The commands of [MS-SMB2] 2.2.1.
const (
	cmdNegotiate uint16 = iota
	cmdSessionSetup
	cmdLogoff
	cmdTreeConnect
	cmdTreeDisconnect
	cmdCreate
	cmdClose
	cmdFlush
	cmdRead
	cmdWrite
	cmdLock
	cmdIoctl
	cmdCancel
	cmdEcho
	cmdQueryDirectory
	cmdChangeNotify
	cmdQueryInfo
	cmdSetInfo
	cmdOplockBreak
)

var commandNames = [...]string{"negotiate", "sessionSetup", "logoff", "treeConnect", "treeDisconnect",
	"create", "close", "flush", "read", "write", "lock", "ioctl", "cancel", "echo", "queryDirectory",
	"changeNotify", "queryInfo", "setInfo", "oplockBreak"}

func commandName(command uint16) string {
	if int(command) < len(commandNames) {
		return commandNames[command]
	}
	return "unknown"
}

// The flags of a header.
const (
	flagResponse  = 0x00000001
	flagAsync     = 0x00000002
	flagRelated   = 0x00000004
	flagSigned    = 0x00000008
	headerSize    = 64
	transformSize = 52
)

// The dialects.
const (
	dialect210      uint16 = 0x0210
	dialect300      uint16 = 0x0300
	dialect302      uint16 = 0x0302
	dialect311      uint16 = 0x0311
	dialectWildcard uint16 = 0x02FF
)

// status is an NT status, by [MS-ERREF] 2.3.1.
type status uint32

const (
	statusSuccess                status = 0
	statusPending                status = 0x00000103
	statusNotifyCleanup          status = 0x0000010B
	statusNotifyEnumDir          status = 0x0000010C
	statusBufferOverflow         status = 0x80000005
	statusNoMoreFiles            status = 0x80000006
	statusUnsuccessful           status = 0xC0000001
	statusNotImplemented         status = 0xC0000002
	statusInvalidInfoClass       status = 0xC0000003
	statusInfoLengthMismatch     status = 0xC0000004
	statusInvalidParameter       status = 0xC000000D
	statusNoSuchFile             status = 0xC000000F
	statusInvalidDeviceRequest   status = 0xC0000010
	statusEndOfFile              status = 0xC0000011
	statusMoreProcessingRequired status = 0xC0000016
	statusAccessDenied           status = 0xC0000022
	statusBufferTooSmall         status = 0xC0000023
	statusObjectNameInvalid      status = 0xC0000033
	statusObjectNameNotFound     status = 0xC0000034
	statusObjectNameCollision    status = 0xC0000035
	statusObjectPathNotFound     status = 0xC000003A
	statusSharingViolation       status = 0xC0000043
	statusEasNotSupported        status = 0xC000004F
	statusFileLockConflict       status = 0xC0000054
	statusLockNotGranted         status = 0xC0000055
	statusDeletePending          status = 0xC0000056
	statusLogonFailure           status = 0xC000006D
	statusRangeNotLocked         status = 0xC000007E
	statusDiskFull               status = 0xC000007F
	statusInsufficientResources  status = 0xC000009A
	statusFileIsADirectory       status = 0xC00000BA
	statusNotSupported           status = 0xC00000BB
	statusNetworkNameDeleted     status = 0xC00000C9
	statusBadNetworkName         status = 0xC00000CC
	statusRequestNotAccepted     status = 0xC00000D0
	statusIODeviceError          status = 0xC0000185
	statusDirectoryNotEmpty      status = 0xC0000101
	statusNotADirectory          status = 0xC0000103
	statusCancelled              status = 0xC0000120
	statusFileClosed             status = 0xC0000128
	statusFSDriverRequired       status = 0xC000019C
	statusUserSessionDeleted     status = 0xC0000203
	statusNotFound               status = 0xC0000225
)

var statusNames = map[status]string{
	statusSuccess: "ok", statusPending: "pending", statusNotifyCleanup: "notify cleanup",
	statusNotifyEnumDir: "notify enum dir", statusBufferOverflow: "buffer overflow",
	statusNoMoreFiles: "no more files", statusUnsuccessful: "unsuccessful",
	statusNotImplemented: "not implemented", statusInvalidInfoClass: "invalid info class",
	statusInfoLengthMismatch: "info length mismatch", statusInvalidParameter: "invalid parameter",
	statusNoSuchFile: "no such file", statusInvalidDeviceRequest: "invalid device request",
	statusEndOfFile: "end of file", statusMoreProcessingRequired: "more processing required",
	statusAccessDenied: "access denied", statusBufferTooSmall: "buffer too small",
	statusObjectNameInvalid: "name invalid", statusObjectNameNotFound: "name not found",
	statusObjectNameCollision: "name collision", statusObjectPathNotFound: "path not found",
	statusSharingViolation: "sharing violation", statusEasNotSupported: "no extended attributes",
	statusFileLockConflict: "lock conflict", statusLockNotGranted: "lock not granted",
	statusDeletePending: "delete pending", statusLogonFailure: "logon failure",
	statusRangeNotLocked: "range not locked", statusDiskFull: "disk full",
	statusInsufficientResources: "insufficient resources", statusFileIsADirectory: "is a folder",
	statusNotSupported: "not supported", statusNetworkNameDeleted: "share gone",
	statusBadNetworkName: "no such share", statusRequestNotAccepted: "request not accepted",
	statusIODeviceError: "i/o error", statusDirectoryNotEmpty: "folder not empty",
	statusNotADirectory: "not a folder", statusCancelled: "cancelled", statusFileClosed: "file closed",
	statusFSDriverRequired: "no dfs", statusUserSessionDeleted: "session gone", statusNotFound: "not found",
}

func (s status) String() string {
	if name, ok := statusNames[s]; ok {
		return name
	}
	return "status " + hex32(uint32(s))
}

func hex32(v uint32) string {
	const digits = "0123456789abcdef"
	b := []byte("0x00000000")
	for i := len(b) - 1; i > 1; i-- {
		b[i] = digits[v&15]
		v >>= 4
	}
	return string(b)
}

// statusOf is the status an error of the operating system is told as.
func statusOf(err error) status {
	switch {
	case err == nil:
		return statusSuccess
	case errors.Is(err, fs.ErrNotExist):
		return statusObjectNameNotFound
	case errors.Is(err, fs.ErrPermission):
		return statusAccessDenied
	case errors.Is(err, fs.ErrExist):
		return statusObjectNameCollision
	case errors.Is(err, syscall.ENOSPC):
		return statusDiskFull
	case errors.Is(err, syscall.ENOTDIR):
		return statusObjectPathNotFound
	case errors.Is(err, syscall.EISDIR):
		return statusFileIsADirectory
	case errors.Is(err, syscall.ENOTEMPTY):
		return statusDirectoryNotEmpty
	case errors.Is(err, syscall.ENAMETOOLONG):
		return statusObjectNameInvalid
	case errors.Is(err, fs.ErrClosed):
		return statusFileClosed
	case errors.Is(err, errors.ErrUnsupported):
		return statusNotSupported
	}
	return statusIODeviceError
}

// header is the header of a request.
type header struct {
	charge    uint16
	command   uint16
	credits   uint16
	flags     uint32
	next      uint32
	messageID uint64
	asyncID   uint64
	treeID    uint32
	sessionID uint64
}

// parseHeader reads the header of a request, which has to be at the start of
// msg.
func parseHeader(msg []byte) (header, bool) {
	if len(msg) < headerSize || string(msg[:4]) != "\xfeSMB" || le.Uint16(msg[4:]) != headerSize {
		return header{}, false
	}
	return header{
		charge:    le.Uint16(msg[6:]),
		command:   le.Uint16(msg[12:]),
		credits:   le.Uint16(msg[14:]),
		flags:     le.Uint32(msg[16:]),
		next:      le.Uint32(msg[20:]),
		messageID: le.Uint64(msg[24:]),
		asyncID:   le.Uint64(msg[32:]),
		treeID:    le.Uint32(msg[36:]),
		sessionID: le.Uint64(msg[40:]),
	}, true
}

// bodySizes is the StructureSize the body of each request has to begin with.
// The fixed part of it is that long, less the byte an odd one counts for the
// variable part.
var bodySizes = [...]uint16{36, 25, 4, 9, 4, 57, 24, 24, 49, 49, 48, 57, 4, 4, 33, 32, 41, 33, 24}

// checkBody reports whether the fixed part of a request is there, after which
// its fields may be read without looking at the length again.
func checkBody(command uint16, body []byte) bool {
	if int(command) >= len(bodySizes) || len(body) < 2 {
		return false
	}
	size := bodySizes[command]
	return le.Uint16(body) == size && len(body) >= int(size&^1)
}

// part is length bytes at offset of a message, as the fields of a request
// name its variable parts, or false when the message does not hold them.
func part(msg []byte, offset, length uint32) ([]byte, bool) {
	if length == 0 {
		return nil, true
	}
	end := uint64(offset) + uint64(length)
	if end > uint64(len(msg)) {
		return nil, false
	}
	return msg[offset:end:end], true
}

// The buffer a response is built in is appended to by these.
func u16(b []byte, v uint16) []byte { return le.AppendUint16(b, v) }
func u32(b []byte, v uint32) []byte { return le.AppendUint32(b, v) }
func u64(b []byte, v uint64) []byte { return le.AppendUint64(b, v) }

func zeros(b []byte, n int) []byte { return append(b, make([]byte, n)...) }

// pad makes the length of b a multiple of n.
func pad(b []byte, n int) []byte {
	if over := len(b) % n; over != 0 {
		return zeros(b, n-over)
	}
	return b
}

// epoch is the number of 100 ns units from 1601, where a FILETIME starts, to
// 1970.
const epoch = 116444736000000000

// filetime is t as a FILETIME, 0 for the zero time.
func filetime(t time.Time) uint64 {
	if t.IsZero() {
		return 0
	}
	v := t.Unix()*10_000_000 + int64(t.Nanosecond())/100 + epoch
	if v < 0 {
		return 0
	}
	return uint64(v)
}

// fromFiletime reads a FILETIME; false for one that says to leave the time as
// it is, which 0 and the negative ones do.
func fromFiletime(v uint64) (time.Time, bool) {
	if v == 0 || v >= 1<<63 {
		return time.Time{}, false
	}
	units := int64(v) - epoch
	return time.Unix(units/10_000_000, units%10_000_000*100), true
}
