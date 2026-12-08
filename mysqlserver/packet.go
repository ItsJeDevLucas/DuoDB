package mysqlserver

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
)

const maxPayload = 1<<24 - 1

// conn reads and writes MySQL packets with sequence numbers.
type pconn struct {
	r   *bufio.Reader
	w   *bufio.Writer
	seq uint8
}

// readPacket reads one logical packet, joining packets of 16 MiB - 1.
func (c *pconn) readPacket() ([]byte, error) {
	var out []byte
	for {
		var hdr [4]byte
		if _, err := io.ReadFull(c.r, hdr[:]); err != nil {
			return nil, err
		}
		n := int(hdr[0]) | int(hdr[1])<<8 | int(hdr[2])<<16
		c.seq = hdr[3] + 1
		if len(out)+n > 1<<30 {
			return nil, errors.New("packet too large")
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(c.r, buf); err != nil {
			return nil, err
		}
		if out == nil && n < maxPayload {
			return buf, nil
		}
		out = append(out, buf...)
		if n < maxPayload {
			return out, nil
		}
	}
}

// writePacket writes payload, splitting it into 16 MiB packets.
func (c *pconn) writePacket(p []byte) error {
	for {
		n := len(p)
		if n > maxPayload {
			n = maxPayload
		}
		hdr := [4]byte{byte(n), byte(n >> 8), byte(n >> 16), c.seq}
		c.seq++
		if _, err := c.w.Write(hdr[:]); err != nil {
			return err
		}
		if _, err := c.w.Write(p[:n]); err != nil {
			return err
		}
		p = p[n:]
		if n < maxPayload {
			return nil
		}
	}
}

func (c *pconn) flush() error { return c.w.Flush() }

// ---- encoding helpers ---------------------------------------------------------

func appendLenEncInt(b []byte, n uint64) []byte {
	switch {
	case n < 251:
		return append(b, byte(n))
	case n < 1<<16:
		return append(b, 0xfc, byte(n), byte(n>>8))
	case n < 1<<24:
		return append(b, 0xfd, byte(n), byte(n>>8), byte(n>>16))
	}
	b = append(b, 0xfe)
	return binary.LittleEndian.AppendUint64(b, n)
}

func appendLenEncString(b []byte, s string) []byte {
	b = appendLenEncInt(b, uint64(len(s)))
	return append(b, s...)
}

func appendLenEncBytes(b []byte, s []byte) []byte {
	b = appendLenEncInt(b, uint64(len(s)))
	return append(b, s...)
}

// reader walks a packet payload.
type reader struct {
	b   []byte
	pos int
	err bool
}

func (r *reader) left() int { return len(r.b) - r.pos }

func (r *reader) byte1() byte {
	if r.pos >= len(r.b) {
		r.err = true
		return 0
	}
	v := r.b[r.pos]
	r.pos++
	return v
}

func (r *reader) bytes(n int) []byte {
	if n < 0 || r.pos+n > len(r.b) {
		r.err = true
		r.pos = len(r.b)
		return nil
	}
	v := r.b[r.pos : r.pos+n]
	r.pos += n
	return v
}

func (r *reader) uint16() uint16 {
	b := r.bytes(2)
	if b == nil {
		return 0
	}
	return binary.LittleEndian.Uint16(b)
}

func (r *reader) uint32() uint32 {
	b := r.bytes(4)
	if b == nil {
		return 0
	}
	return binary.LittleEndian.Uint32(b)
}

func (r *reader) uint64() uint64 {
	b := r.bytes(8)
	if b == nil {
		return 0
	}
	return binary.LittleEndian.Uint64(b)
}

func (r *reader) nulString() string {
	for i := r.pos; i < len(r.b); i++ {
		if r.b[i] == 0 {
			s := string(r.b[r.pos:i])
			r.pos = i + 1
			return s
		}
	}
	s := string(r.b[r.pos:])
	r.pos = len(r.b)
	return s
}

func (r *reader) lenEncInt() (uint64, bool) {
	c := r.byte1()
	switch c {
	case 0xfb:
		return 0, true // NULL
	case 0xfc:
		return uint64(r.uint16()), false
	case 0xfd:
		b := r.bytes(3)
		if b == nil {
			return 0, false
		}
		return uint64(b[0]) | uint64(b[1])<<8 | uint64(b[2])<<16, false
	case 0xfe:
		return r.uint64(), false
	}
	return uint64(c), false
}

func (r *reader) lenEncBytes() []byte {
	n, null := r.lenEncInt()
	if null {
		return nil
	}
	return r.bytes(int(n))
}
