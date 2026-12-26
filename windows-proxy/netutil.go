package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

type prefixConn struct {
	net.Conn
	prefix []byte
}

func (c *prefixConn) Read(p []byte) (int, error) {
	if len(c.prefix) > 0 {
		n := copy(p, c.prefix)
		c.prefix = c.prefix[n:]
		return n, nil
	}
	return c.Conn.Read(p)
}

func discardHeaders(br *bufio.Reader) error {
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return err
		}
		if strings.TrimSpace(line) == "" {
			return nil
		}
	}
}

func splitTarget(target string) (string, string, error) {
	host, port, err := net.SplitHostPort(target)
	if err == nil {
		if host == "" {
			return "", "", errors.New("empty host")
		}
		if port == "" {
			port = "443"
		}
		return host, port, nil
	}
	host = strings.Trim(target, "[]")
	if host == "" {
		return "", "", errors.New("empty host")
	}
	return host, "443", nil
}

func normalizeHost(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	return strings.TrimSuffix(host, ".")
}

func hostWithoutPort(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return normalizeHost(h)
	}
	return normalizeHost(strings.Trim(host, "[]"))
}

func readClientHello(conn net.Conn) ([]byte, string, error) {
	var raw []byte
	var handshake []byte
	for {
		header := make([]byte, 5)
		if _, err := io.ReadFull(conn, header); err != nil {
			return nil, "", err
		}
		if header[0] != 0x16 {
			return nil, "", fmt.Errorf("expected TLS handshake record, got %d", header[0])
		}
		length := int(binary.BigEndian.Uint16(header[3:5]))
		if length <= 0 || length > 1<<16 {
			return nil, "", fmt.Errorf("invalid TLS record length %d", length)
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(conn, payload); err != nil {
			return nil, "", err
		}
		raw = append(raw, header...)
		raw = append(raw, payload...)
		handshake = append(handshake, payload...)
		if len(handshake) < 4 {
			continue
		}
		if handshake[0] != 0x01 {
			return nil, "", fmt.Errorf("expected ClientHello, got handshake type %d", handshake[0])
		}
		hsLen := int(handshake[1])<<16 | int(handshake[2])<<8 | int(handshake[3])
		if len(handshake) < 4+hsLen {
			continue
		}
		return raw, parseSNI(handshake[4 : 4+hsLen]), nil
	}
}

func parseSNI(body []byte) string {
	if len(body) < 34 {
		return ""
	}
	pos := 34
	if pos >= len(body) {
		return ""
	}
	sidLen := int(body[pos])
	pos++
	if pos+sidLen+2 > len(body) {
		return ""
	}
	pos += sidLen
	csLen := int(binary.BigEndian.Uint16(body[pos : pos+2]))
	pos += 2
	if pos+csLen+1 > len(body) {
		return ""
	}
	pos += csLen
	compLen := int(body[pos])
	pos++
	if pos+compLen+2 > len(body) {
		return ""
	}
	pos += compLen
	extLen := int(binary.BigEndian.Uint16(body[pos : pos+2]))
	pos += 2
	if pos+extLen > len(body) {
		extLen = len(body) - pos
	}
	end := pos + extLen
	for pos+4 <= end {
		typ := binary.BigEndian.Uint16(body[pos : pos+2])
		l := int(binary.BigEndian.Uint16(body[pos+2 : pos+4]))
		pos += 4
		if pos+l > end {
			return ""
		}
		if typ == 0 {
			data := body[pos : pos+l]
			if len(data) < 2 {
				return ""
			}
			listLen := int(binary.BigEndian.Uint16(data[:2]))
			if 2+listLen > len(data) {
				listLen = len(data) - 2
			}
			p := 2
			for p+3 <= 2+listLen {
				nameType := data[p]
				nameLen := int(binary.BigEndian.Uint16(data[p+1 : p+3]))
				p += 3
				if p+nameLen > len(data) {
					return ""
				}
				if nameType == 0 {
					return normalizeHost(string(data[p : p+nameLen]))
				}
				p += nameLen
			}
			return ""
		}
		pos += l
	}
	return ""
}

func passThroughTo(conn net.Conn, initial []byte, addr, host string) {
	upstream, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		logf("passthrough %s: dial %s failed: %v", host, addr, err)
		return
	}
	defer upstream.Close()
	if _, err := upstream.Write(initial); err != nil {
		logf("passthrough %s: writing ClientHello failed: %v", host, err)
		return
	}
	conn.SetDeadline(time.Time{})
	upstream.SetDeadline(time.Time{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		io.Copy(upstream, conn)
		if cw, ok := upstream.(interface{ CloseWrite() error }); ok {
			cw.CloseWrite()
		} else {
			upstream.Close()
		}
	}()
	go func() {
		defer wg.Done()
		io.Copy(conn, upstream)
		if cw, ok := conn.(interface{ CloseWrite() error }); ok {
			cw.CloseWrite()
		} else {
			conn.Close()
		}
	}()
	wg.Wait()
}
