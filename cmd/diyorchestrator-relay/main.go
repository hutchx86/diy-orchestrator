// Command diyorchestrator-relay forwards the LAN listener to the loopback
// orchestrator, but only for clients on local or private address ranges.
// Public clients get a plain 403: plaintext HTTP is not exposed to the
// internet. A TLS terminator can replace this relay when a public deployment
// has a certificate.
//
// The relay is a plain TCP forwarder, so the orchestrator sees every relayed
// client as the loopback address. Do not list loopback in -trusted-proxy while
// this relay runs: relayed clients could then set X-Forwarded-For themselves.
package main

import (
	"flag"
	"io"
	"log"
	"net"
	"strings"
	"time"
)

// connection limits: a slow or idle peer cannot hold relay goroutines and
// orchestrator connections forever.
const (
	defaultMaxConns = 256
	idleTimeout     = 5 * time.Minute
)

func main() {
	listen := flag.String("listen", "0.0.0.0:8099", "TCP listen address")
	target := flag.String("target", "127.0.0.1:8097", "orchestrator TCP target")
	maxConns := flag.Int("max-conns", defaultMaxConns, "maximum concurrent relayed connections")
	flag.Parse()
	if *maxConns <= 0 {
		log.Fatal("-max-conns must be positive")
	}
	slots := make(chan struct{}, *maxConns)

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("diyorchestrator-relay: %s -> %s, public plaintext denied", *listen, *target)
	for {
		conn, err := ln.Accept()
		if err != nil {
			log.Printf("relay: accept: %v", err)
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			log.Printf("relay: connection limit %d reached; refusing %s", *maxConns, conn.RemoteAddr())
			_ = conn.Close()
			continue
		}
		go func() {
			defer func() { <-slots }()
			handle(conn, *target)
		}()
	}
}

func handle(client net.Conn, target string) {
	defer client.Close()
	host, _, err := net.SplitHostPort(client.RemoteAddr().String())
	if err != nil {
		return
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil || !localIP(ip) {
		log.Printf("relay: denied plaintext client %s", host)
		_, _ = io.WriteString(client, "HTTP/1.1 403 Forbidden\r\n"+
			"Content-Type: text/plain; charset=utf-8\r\n"+
			"Connection: close\r\n\r\n"+
			"Plaintext HTTP is only allowed from local or private addresses.\r\n")
		return
	}

	upstream, err := net.DialTimeout("tcp", target, 10*time.Second)
	if err != nil {
		log.Printf("relay: dial %s: %v", target, err)
		_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n")
		return
	}
	defer upstream.Close()

	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(idleConn{upstream, idleTimeout}, idleConn{client, idleTimeout})
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(idleConn{client, idleTimeout}, idleConn{upstream, idleTimeout})
		done <- struct{}{}
	}()
	<-done
}

// idleConn extends the deadline on every read and write, so a connection
// closes only after it has been silent for the timeout.
type idleConn struct {
	net.Conn
	timeout time.Duration
}

func (c idleConn) Read(p []byte) (int, error) {
	_ = c.Conn.SetDeadline(time.Now().Add(c.timeout))
	return c.Conn.Read(p)
}

func (c idleConn) Write(p []byte) (int, error) {
	_ = c.Conn.SetDeadline(time.Now().Add(c.timeout))
	return c.Conn.Write(p)
}

var cgnat = &net.IPNet{
	IP:   net.IPv4(100, 64, 0, 0),
	Mask: net.CIDRMask(10, 32),
}

func localIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		return cgnat.Contains(v4)
	}
	return false
}
