package smb

import (
	"errors"
	"io"
	"slices"
)

// The control codes that are answered.
const (
	ioctlPipeTransceive = 0x0011C017
	ioctlResumeKey      = 0x00140078
	ioctlValidate       = 0x00140204
	ioctlCopyChunk      = 0x001440F2
	ioctlCopyChunkWrite = 0x001480F2
	ioctlReferrals      = 0x00060194
	ioctlReferralsEx    = 0x000601B0

	maxChunks    = 256
	maxChunk     = 1 << 20
	maxChunkCopy = 16 << 20
)

func (r *request) ioctl() (status, []byte) {
	code, id := le.Uint32(r.body[4:]), readFileID(r.body[8:])
	input, ok := part(r.msg, le.Uint32(r.body[24:]), le.Uint32(r.body[28:]))
	room := le.Uint32(r.body[44:])
	if !ok || le.Uint32(r.body[48:]) != 1 {
		return statusInvalidParameter, nil
	}
	if room > maxTransfer {
		return statusInvalidParameter, nil
	}
	var state status
	var output []byte
	switch code {
	case ioctlValidate:
		if state, output = r.validate(input); state != statusSuccess {
			return state, nil
		}
		id = relatedFile
	case ioctlReferrals, ioctlReferralsEx:
		return statusFSDriverRequired, nil
	case ioctlPipeTransceive:
		o, state := r.openFile(id)
		if state != statusSuccess {
			return state, nil
		}
		if o.pipe == nil || !o.pipe.call(r, input) {
			return statusInvalidParameter, nil
		}
		data, more := o.pipe.next(int(room))
		if more {
			return statusBufferOverflow, ioctlBody(code, id, data)
		}
		return statusSuccess, ioctlBody(code, id, data)
	case ioctlResumeKey:
		o, state := r.openFile(id)
		if state != statusSuccess {
			return state, nil
		}
		output = zeros(u64(nil, o.id), 24)
	case ioctlCopyChunk, ioctlCopyChunkWrite:
		o, state := r.openFile(id)
		if state != statusSuccess {
			return state, nil
		}
		if state, output = r.copyChunks(o, input); output == nil {
			return state, nil
		}
		return state, ioctlBody(code, id, output)
	default:
		return statusInvalidDeviceRequest, nil
	}
	if len(output) > int(room) {
		return statusBufferTooSmall, nil
	}
	return state, ioctlBody(code, id, output)
}

func ioctlBody(code uint32, id fileID, output []byte) []byte {
	b := u32(u32(nil, 49), code)
	b = u64(u64(b, id.persistent), id.volatile)
	b = u32(u32(b, headerSize+48), 0)
	b = u32(u32(b, headerSize+48), uint32(len(output)))
	b = u64(b, 0)
	return append(b, output...)
}

// validate repeats what was negotiated, in an answer that is signed, by which
// a client of SMB 3.0 finds out that somebody changed it on the way. One whose
// own offer came in changed is cut off.
func (r *request) validate(input []byte) (status, []byte) {
	c := r.c
	if len(input) < 24 || c.dialect == dialect311 {
		c.end()
		return statusInvalidParameter, nil
	}
	count := int(le.Uint16(input[22:]))
	var dialects []uint16
	if len(input) >= 24+2*count {
		for i := range count {
			dialects = append(dialects, le.Uint16(input[24+2*i:]))
		}
	}
	if le.Uint32(input) != c.clientCaps || [16]byte(input[4:20]) != c.clientGUID ||
		le.Uint16(input[20:]) != c.clientMode || !slices.Equal(dialects, c.clientDialects) {
		r.log.Warn("smb negotiation was tampered with, closing the connection", "address", addressOnly(c.remote))
		c.end()
		return statusAccessDenied, nil
	}
	b := u32(nil, c.capabilities(c.dialect))
	b = append(b, c.server.guid[:]...)
	return statusSuccess, u16(u16(b, securityMode), c.dialect)
}

// copyChunks copies parts of a file into another without sending them to the
// client and back.
func (r *request) copyChunks(to *open, input []byte) (status, []byte) {
	limits := u32(u32(u32(nil, maxChunks), maxChunk), maxChunkCopy)
	if len(input) < 32 {
		return statusInvalidParameter, nil
	}
	from := r.sess.files[le.Uint64(input)]
	if from == nil || from.pipe != nil {
		return statusObjectNameNotFound, nil
	}
	count := le.Uint32(input[24:])
	if count > maxChunks || len(input) < 32+24*int(count) {
		return statusInvalidParameter, limits
	}
	if from.isDir || to.isDir || to.pipe != nil {
		return statusInvalidDeviceRequest, nil
	}
	table := r.c.server.files
	if from.access&accessRead == 0 || !from.created && !r.tree.grant.perms.FileRetrieve {
		return r.denied(table.at(from).Virtual, "allowUserFileRetrieve"), nil
	}
	if state := r.mayChange(to); state != statusSuccess {
		return state, nil
	}
	var total uint64
	for i := range int(count) {
		length := le.Uint32(input[32+24*i+16:])
		if total += uint64(length); length > maxChunk || length == 0 || total > maxChunkCopy {
			return statusInvalidParameter, limits
		}
	}

	fromAt, toAt := table.at(from).Virtual, table.at(to).Virtual
	for i := range int(count) {
		chunk := input[32+24*i:]
		source, target, length := le.Uint64(chunk), le.Uint64(chunk[8:]), uint64(le.Uint32(chunk[16:]))
		if source > 1<<62 || target > 1<<62 {
			return statusInvalidParameter, nil
		}
		if table.locked(from, source, length, false) || table.locked(to, target, length, true) {
			return statusFileLockConflict, nil
		}
	}

	first, second := from, to
	if to.before(from) < 0 {
		first, second = to, from
	}
	first.fileMu.RLock()
	defer first.fileMu.RUnlock()
	if second != first {
		second.fileMu.RLock()
		defer second.fileMu.RUnlock()
	}
	if from.file == nil || to.file == nil {
		return statusFileClosed, nil
	}
	total = 0
	for i := range int(count) {
		chunk := input[32+24*i:]
		source, target, length := le.Uint64(chunk), le.Uint64(chunk[8:]), le.Uint32(chunk[16:])
		buf := make([]byte, length)
		if _, err := from.file.ReadAt(buf, int64(source)); err != nil {
			if errors.Is(err, io.EOF) {
				// a part the file does not have
				return statusInvalidParameter, nil
			}
			return r.failed(fromAt, err), nil
		}
		n, err := to.file.WriteAt(buf, int64(target))
		to.wrote.Add(int64(n))
		if err != nil {
			to.failed = err
			return r.failed(toAt, err), nil
		}
		total += uint64(length)
	}
	return statusSuccess, u32(u32(u32(nil, count), 0), uint32(total))
}
