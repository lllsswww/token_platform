package auth

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

type ldapIdentity struct {
	Sub    string
	Email  string
	Name   string
	Groups []string
}

func ldapAuthenticate(extra IdPExtra, username, password string) (ldapIdentity, error) {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return ldapIdentity{}, ErrInvalidCredentials
	}
	if extra.Test {
		if extra.TestPassword != "" && password != extra.TestPassword {
			return ldapIdentity{}, ErrInvalidCredentials
		}
		return ldapIdentity{
			Sub:    username,
			Name:   username,
			Groups: extra.TestGroups,
		}, nil
	}
	host := strings.TrimSpace(extra.Host)
	if host == "" {
		return ldapIdentity{}, fmt.Errorf("ldap host required")
	}
	tmpl := extra.BindDNTemplate
	if tmpl == "" {
		tmpl = "{username}"
	}
	dn := strings.ReplaceAll(tmpl, "{username}", ldapEscape(username))
	addr := strings.TrimPrefix(strings.TrimPrefix(host, "ldaps://"), "ldap://")
	if !strings.Contains(addr, ":") {
		if extra.StartTLS || strings.HasPrefix(host, "ldaps") {
			addr += ":636"
		} else {
			addr += ":389"
		}
	}
	useTLS := extra.StartTLS || strings.HasPrefix(host, "ldaps") || strings.HasSuffix(addr, ":636")
	if err := ldapSimpleBind(addr, dn, password, useTLS); err != nil {
		if strings.Contains(err.Error(), "bind failed") {
			return ldapIdentity{}, ErrInvalidCredentials
		}
		return ldapIdentity{}, err
	}
	return ldapIdentity{Sub: username, Name: username, Groups: extra.TestGroups}, nil
}

func ldapSimpleBind(addr, dn, password string, useTLS bool) error {
	d := net.Dialer{Timeout: 8 * time.Second}
	var conn net.Conn
	var err error
	if useTLS {
		conn, err = tls.DialWithDialer(&d, "tcp", addr, &tls.Config{
			ServerName: hostOnly(addr),
			MinVersion: tls.VersionTLS12,
		})
	} else {
		conn, err = d.Dial("tcp", addr)
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	msg := berSequence(0x30, append(
		berInt(1),
		berSequence(0x60, append(
			berInt(3),
			append(berOctet(0x04, []byte(dn)), berOctet(0x80, []byte(password))...)...,
		))...,
	))
	if _, err := conn.Write(msg); err != nil {
		return err
	}
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		return err
	}
	if hdr[0] != 0x30 {
		return fmt.Errorf("ldap: unexpected tag")
	}
	restLen, n, err := readBERLen(hdr[1], conn)
	if err != nil {
		return err
	}
	_ = n
	body := make([]byte, restLen)
	if _, err := io.ReadFull(conn, body); err != nil {
		return err
	}
	if !ldapBindOK(body) {
		return fmt.Errorf("ldap bind failed")
	}
	return nil
}

func ldapBindOK(body []byte) bool {
	// Skip messageID integer, look for BindResponse application 1 (0x61)
	i := 0
	if i >= len(body) || body[i] != 0x02 {
		return false
	}
	i++
	l, n, err := readBERLen(body[i], nil)
	if err != nil {
		return false
	}
	i += 1 + n + l
	if i >= len(body) || body[i] != 0x61 {
		return false
	}
	i++
	_, n, err = readBERLen(body[i], nil)
	if err != nil {
		return false
	}
	i += 1 + n
	if i >= len(body) || body[i] != 0x0a {
		return false
	}
	i++
	enumLen := int(body[i])
	i++
	if enumLen <= 0 || i+enumLen > len(body) {
		return false
	}
	code := 0
	for _, b := range body[i : i+enumLen] {
		code = code<<8 + int(b)
	}
	return code == 0
}

func readBERLen(first byte, r io.Reader) (length int, extra int, err error) {
	if first < 0x80 {
		return int(first), 0, nil
	}
	n := int(first & 0x7f)
	if n == 0 || n > 4 {
		return 0, 0, fmt.Errorf("ldap: bad length")
	}
	buf := make([]byte, n)
	if r != nil {
		if _, err := io.ReadFull(r, buf); err != nil {
			return 0, 0, err
		}
	}
	v := 0
	for _, b := range buf {
		v = v<<8 + int(b)
	}
	return v, n, nil
}

func berLen(n int) []byte {
	if n < 0x80 {
		return []byte{byte(n)}
	}
	var b []byte
	for v := n; v > 0; v >>= 8 {
		b = append([]byte{byte(v)}, b...)
	}
	return append([]byte{byte(0x80 | len(b))}, b...)
}

func berSequence(tag byte, inner []byte) []byte {
	return append([]byte{tag}, append(berLen(len(inner)), inner...)...)
}

func berInt(v int) []byte {
	var b []byte
	if v == 0 {
		b = []byte{0}
	} else {
		for x := v; x > 0; x >>= 8 {
			b = append([]byte{byte(x)}, b...)
		}
		if b[0]&0x80 != 0 {
			b = append([]byte{0}, b...)
		}
	}
	return append([]byte{0x02}, append(berLen(len(b)), b...)...)
}

func berOctet(tag byte, v []byte) []byte {
	return append([]byte{tag}, append(berLen(len(v)), v...)...)
}

func hostOnly(addr string) string {
	h, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return h
}

func ldapEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `,`, `\,`)
	s = strings.ReplaceAll(s, `+`, `\+`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, `<`, `\<`)
	s = strings.ReplaceAll(s, `>`, `\>`)
	s = strings.ReplaceAll(s, `;`, `\;`)
	s = strings.ReplaceAll(s, `=`, `\=`)
	return s
}
