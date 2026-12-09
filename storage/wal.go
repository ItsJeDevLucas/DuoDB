package storage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
)

// frame layout: [payload length u32][crc32 of payload u32][payload]. Payload:
// uvarint op count, then per op: kind byte, uvarint key length, key, and for
// puts: uvarint value length, value, varint expiry
func encodeOps(ops []*op) []byte {
	var b []byte
	b = binary.AppendUvarint(b, uint64(len(ops)))
	for _, o := range ops {
		b = append(b, byte(o.kind))
		b = binary.AppendUvarint(b, uint64(len(o.key)))
		b = append(b, o.key...)
		if o.kind == opPut {
			b = binary.AppendUvarint(b, uint64(len(o.val)))
			b = append(b, o.val...)
			b = binary.AppendVarint(b, o.expires)
		}
	}
	return b
}

var errCorrupt = errors.New("corrupt frame")

func decodeOps(b []byte) ([]*op, error) {
	r := bytes.NewReader(b)
	n, err := binary.ReadUvarint(r)
	if err != nil {
		return nil, errCorrupt
	}
	readBytes := func() ([]byte, error) {
		l, err := binary.ReadUvarint(r)
		if err != nil || l > uint64(r.Len()) {
			return nil, errCorrupt
		}
		buf := make([]byte, l)
		_, err = io.ReadFull(r, buf)
		return buf, err
	}
	ops := make([]*op, 0, min(n, 1024))
	for i := uint64(0); i < n; i++ {
		k, err := r.ReadByte()
		if err != nil {
			return nil, errCorrupt
		}
		key, err := readBytes()
		if err != nil {
			return nil, errCorrupt
		}
		o := &op{kind: opKind(k), key: string(key)}
		switch o.kind {
		case opPut:
			if o.val, err = readBytes(); err != nil {
				return nil, errCorrupt
			}
			if o.expires, err = binary.ReadVarint(r); err != nil {
				return nil, errCorrupt
			}
		case opDel:
		default:
			return nil, errCorrupt
		}
		ops = append(ops, o)
	}
	return ops, nil
}

func (e *Engine) writeFrame(payload []byte) error {
	frame := make([]byte, 8, 8+len(payload))
	binary.LittleEndian.PutUint32(frame[0:4], uint32(len(payload)))
	binary.LittleEndian.PutUint32(frame[4:8], crc32.ChecksumIEEE(payload))
	frame = append(frame, payload...)
	e.syncMu.Lock()
	defer e.syncMu.Unlock()
	if _, err := e.wal.Write(frame); err != nil {
		return fmt.Errorf("storage: writing WAL: %w", err)
	}
	e.walSize += int64(len(frame))
	switch e.opts.Sync {
	case SyncAlways:
		if err := e.wal.Sync(); err != nil {
			return fmt.Errorf("storage: syncing WAL: %w", err)
		}
	case SyncBatch:
		e.dirty = true
	}
	return nil
}

func crcOf(b []byte) uint32 { return crc32.ChecksumIEEE(b) }
