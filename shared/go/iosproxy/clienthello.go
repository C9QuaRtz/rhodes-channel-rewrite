package iosproxy

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
)

const maxClientHelloBytes = 1 << 20

// PrefixedConn replays bytes that were consumed while peeking at a stream
// before transparently forwarding the rest of the connection.
type prefixedConn struct {
	net.Conn
	prefix []byte
}

func (c *prefixedConn) Read(p []byte) (int, error) {
	if len(c.prefix) > 0 {
		n := copy(p, c.prefix)
		c.prefix = c.prefix[n:]
		return n, nil
	}
	return c.Conn.Read(p)
}

// NewPrefixedConn yields prefix before reading from conn. It is used when
// bytes already buffered by the CONNECT parser must be replayed into the TLS
// ClientHello reader.
func NewPrefixedConn(conn net.Conn, prefix []byte) net.Conn {
	if len(prefix) == 0 {
		return conn
	}
	return &prefixedConn{Conn: conn, prefix: append([]byte(nil), prefix...)}
}

// ReadClientHello reads TLS handshake records until a complete ClientHello is
// available and returns the exact bytes read along with the SNI host name.
func ReadClientHello(conn net.Conn) ([]byte, string, error) {
	var rawBytes []byte
	var handshake []byte
	for {
		header := make([]byte, 5)
		if _, err := io.ReadFull(conn, header); err != nil {
			return nil, "", err
		}
		if header[0] != 0x16 {
			return nil, "", fmt.Errorf("expected TLS handshake record, got content type 0x%02x", header[0])
		}
		recordLen := int(binary.BigEndian.Uint16(header[3:5]))
		if recordLen <= 0 || recordLen > 1<<16 {
			return nil, "", fmt.Errorf("invalid TLS record length %d", recordLen)
		}
		payload := make([]byte, recordLen)
		if _, err := io.ReadFull(conn, payload); err != nil {
			return nil, "", err
		}
		rawBytes = append(rawBytes, header...)
		rawBytes = append(rawBytes, payload...)
		handshake = append(handshake, payload...)
		if len(handshake) < 4 {
			if len(rawBytes) > maxClientHelloBytes {
				return nil, "", errors.New("ClientHello is too large")
			}
			continue
		}
		if handshake[0] != 0x01 {
			return nil, "", fmt.Errorf("expected ClientHello, got handshake type 0x%02x", handshake[0])
		}
		helloLen := int(handshake[1])<<16 | int(handshake[2])<<8 | int(handshake[3])
		if helloLen > maxClientHelloBytes {
			return nil, "", errors.New("ClientHello is too large")
		}
		if len(handshake) >= 4+helloLen {
			return rawBytes, ParseServerName(handshake[4 : 4+helloLen]), nil
		}
		if len(rawBytes) > maxClientHelloBytes {
			return nil, "", errors.New("ClientHello is too large")
		}
	}
}

type byteReader struct {
	data []byte
	off  int
}

func (r *byteReader) remaining() int {
	return len(r.data) - r.off
}

func (r *byteReader) take(n int) ([]byte, bool) {
	if n < 0 || r.off+n > len(r.data) {
		return nil, false
	}
	out := r.data[r.off : r.off+n]
	r.off += n
	return out, true
}

func (r *byteReader) u8() (byte, bool) {
	value, ok := r.take(1)
	if !ok {
		return 0, false
	}
	return value[0], true
}

func (r *byteReader) u16() (int, bool) {
	value, ok := r.take(2)
	if !ok {
		return 0, false
	}
	return int(binary.BigEndian.Uint16(value)), true
}

// ParseServerName extracts the SNI host_name from a ClientHello body (without
// the TLS record header or handshake header).
func ParseServerName(hello []byte) string {
	cursor := &byteReader{data: hello}
	if _, ok := cursor.take(2 + 32); !ok {
		return ""
	}
	sessionLen, ok := cursor.u8()
	if !ok {
		return ""
	}
	if _, ok := cursor.take(int(sessionLen)); !ok {
		return ""
	}
	cipherLen, ok := cursor.u16()
	if !ok {
		return ""
	}
	if _, ok := cursor.take(cipherLen); !ok {
		return ""
	}
	compressionLen, ok := cursor.u8()
	if !ok {
		return ""
	}
	if _, ok := cursor.take(int(compressionLen)); !ok {
		return ""
	}
	if cursor.remaining() == 0 {
		return ""
	}
	extensionsLen, ok := cursor.u16()
	if !ok {
		return ""
	}
	extensions, ok := cursor.take(extensionsLen)
	if !ok {
		return ""
	}
	extCursor := &byteReader{data: extensions}
	for extCursor.remaining() >= 4 {
		extensionType, ok := extCursor.u16()
		if !ok {
			return ""
		}
		extensionLen, ok := extCursor.u16()
		if !ok {
			return ""
		}
		extensionData, ok := extCursor.take(extensionLen)
		if !ok {
			return ""
		}
		if extensionType != 0 {
			continue
		}
		serverNames := &byteReader{data: extensionData}
		listLen, ok := serverNames.u16()
		if !ok {
			return ""
		}
		nameList, ok := serverNames.take(listLen)
		if !ok {
			return ""
		}
		names := &byteReader{data: nameList}
		for names.remaining() >= 3 {
			nameType, _ := names.u8()
			nameLen, ok := names.u16()
			if !ok {
				return ""
			}
			name, ok := names.take(nameLen)
			if !ok {
				return ""
			}
			if nameType == 0 {
				return NormalizeHost(string(name))
			}
		}
		return ""
	}
	return ""
}

// NormalizeHost lowercases and trims a host name and removes a trailing dot.
func NormalizeHost(value string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(value)), ".")
}

// ParseTargets parses a comma-separated SNI target list.
func ParseTargets(raw string) (map[string]struct{}, []string, error) {
	targets := make(map[string]struct{})
	order := make([]string, 0)
	for _, part := range strings.Split(raw, ",") {
		host := NormalizeHost(part)
		if host == "" {
			continue
		}
		if _, exists := targets[host]; exists {
			continue
		}
		targets[host] = struct{}{}
		order = append(order, host)
	}
	if len(order) == 0 {
		return nil, nil, errors.New("at least one target is required")
	}
	return targets, order, nil
}
