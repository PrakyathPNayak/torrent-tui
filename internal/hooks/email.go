// emailNotify sends a finish/error notification through SMTP using the
// configured credentials. TLS modes: "none", "tls" (implicit), "starttls".
// Failures are silent — we don't want a flaky mail server to backpressure
// torrent completion handling.
package hooks

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strconv"
	"time"

	"torrent-tui/internal/config"
)

func emailNotify(cfg config.Email, subject, body string) {
	if !cfg.Enabled || cfg.Host == "" || cfg.From == "" || cfg.To == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := sendMail(ctx, cfg, subject, body); err != nil {
			_ = err
		}
	}()
}

func sendMail(ctx context.Context, cfg config.Email, subject, body string) error {
	port := cfg.Port
	if port == 0 {
		switch cfg.TLS {
		case "tls":
			port = 465
		default:
			port = 587
		}
	}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(port))
	d := net.Dialer{Timeout: 10 * time.Second}
	var conn net.Conn
	var err error
	if cfg.TLS == "tls" {
		conn, err = tls.DialWithDialer(&d, "tcp", addr, &tls.Config{ServerName: cfg.Host})
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return err
	}
	defer conn.Close()

	c, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		return err
	}
	defer c.Quit()

	if cfg.TLS == "starttls" {
		if err := c.StartTLS(&tls.Config{ServerName: cfg.Host}); err != nil {
			return err
		}
	}
	if cfg.Username != "" {
		auth := smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)
		if err := c.Auth(auth); err != nil {
			return err
		}
	}
	if err := c.Mail(cfg.From); err != nil {
		return err
	}
	if err := c.Rcpt(cfg.To); err != nil {
		return err
	}
	wc, err := c.Data()
	if err != nil {
		return err
	}
	defer wc.Close()
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n",
		cfg.From, cfg.To, subject, body)
	_, err = wc.Write([]byte(msg))
	return err
}
