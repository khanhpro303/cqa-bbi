package notifications

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/mail"
	"net/netip"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

const smtpRouteTimeout = 15 * time.Second

type smtpResponseConn struct {
	net.Conn
	inbound io.LimitedReader
}

func (c *smtpResponseConn) Read(p []byte) (int, error) {
	return c.inbound.Read(p)
}

type smtpRouteNotifier struct {
	route    NotificationRoute
	password string
}

func (n *smtpRouteNotifier) Send(ctx context.Context, subject, body string) error {
	from, err := mail.ParseAddress(n.route.From)
	if err != nil {
		return errors.New("invalid SMTP sender address")
	}
	recipients, err := mail.ParseAddressList(n.route.To)
	if err != nil {
		return errors.New("invalid SMTP recipient address")
	}
	ctx, cancel := context.WithTimeout(ctx, smtpRouteTimeout)
	defer cancel()
	client, closeConnection, err := n.connect(ctx)
	if err != nil {
		return err
	}
	defer closeConnection()
	if n.route.SMTPUser != "" {
		if err := client.Auth(smtp.PlainAuth("", n.route.SMTPUser, n.password, n.route.SMTPHost)); err != nil {
			return smtpRouteError(ctx, "authentication failed", err)
		}
	}
	if err := client.Mail(from.Address); err != nil {
		return smtpRouteError(ctx, "sender was rejected", err)
	}
	headerRecipients := make([]string, 0, len(recipients))
	for _, recipient := range recipients {
		if err := client.Rcpt(recipient.Address); err != nil {
			return smtpRouteError(ctx, "recipient was rejected", err)
		}
		headerRecipients = append(headerRecipients, recipient.String())
	}
	writer, err := client.Data()
	if err != nil {
		return smtpRouteError(ctx, "message was rejected", err)
	}
	cleanSubject := strings.NewReplacer("\r", " ", "\n", " ").Replace(subject)
	_, err = fmt.Fprintf(writer, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/html; charset=UTF-8\r\n\r\n%s",
		from.String(), strings.Join(headerRecipients, ", "), mime.QEncoding.Encode("UTF-8", cleanSubject), body)
	if err != nil {
		return smtpRouteError(ctx, "message transmission failed", err)
	}
	if err := writer.Close(); err != nil {
		return smtpRouteError(ctx, "message was rejected", err)
	}
	_ = client.Quit() // The server already accepted the DATA command.
	return nil
}

func (n *smtpRouteNotifier) HealthCheck(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, smtpRouteTimeout)
	defer cancel()
	_, closeConnection, err := n.connect(ctx)
	if err == nil {
		closeConnection()
	}
	return err
}

func (n *smtpRouteNotifier) connect(ctx context.Context) (*smtp.Client, func(), error) {
	port := n.route.SMTPPort
	if port != 465 && port != 587 && port != 2525 {
		return nil, nil, errors.New("SMTP route requires port 465, 587 or 2525")
	}
	host := n.route.SMTPHost
	conn, err := dialSMTPRoute(ctx, host, port)
	if err != nil {
		return nil, nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	closeConnection := func() {
		stop()
		_ = conn.Close()
	}
	tlsConf := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	// Bound server greetings, capabilities, TLS handshake, and replies across the session.
	var secured net.Conn = &smtpResponseConn{Conn: conn, inbound: io.LimitedReader{R: conn, N: 512 << 10}}
	if port == 465 {
		tlsConn := tls.Client(secured, tlsConf)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			closeConnection()
			return nil, nil, smtpRouteError(ctx, "TLS verification failed", err)
		}
		secured = tlsConn
	}
	client, err := smtp.NewClient(secured, host)
	if err != nil {
		closeConnection()
		return nil, nil, smtpRouteError(ctx, "server greeting failed", err)
	}
	if port != 465 {
		if err := client.StartTLS(tlsConf); err != nil {
			closeConnection()
			return nil, nil, smtpRouteError(ctx, "STARTTLS failed", err)
		}
	}
	return client, closeConnection, nil
}

func dialSMTPRoute(ctx context.Context, host string, port int) (net.Conn, error) {
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addresses) == 0 {
		return nil, smtpRouteError(ctx, "host lookup failed", err)
	}
	for _, ip := range addresses {
		if !publicSMTPAddress(ip) {
			return nil, errors.New("SMTP route requires a public server")
		}
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	for _, ip := range addresses {
		// Dial the checked address directly and keep the hostname for TLS verification.
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(port)))
		if err == nil {
			return conn, nil
		}
	}
	return nil, smtpRouteError(ctx, "connection failed", nil)
}

var smtpIPv6Unicast = netip.MustParsePrefix("2000::/3")

var reservedSMTPAddresses = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("168.63.129.16/32"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
}

func publicSMTPAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() || (ip.Is6() && !smtpIPv6Unicast.Contains(ip)) {
		return false
	}
	for _, reserved := range reservedSMTPAddresses {
		if reserved.Contains(ip) {
			return false
		}
	}
	return true
}

func smtpRouteError(ctx context.Context, message string, cause error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var serverError *textproto.Error
	if errors.As(cause, &serverError) {
		return fmt.Errorf("SMTP %s (code %d)", message, serverError.Code)
	}
	return fmt.Errorf("SMTP %s", message)
}
