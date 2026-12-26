package service

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// startEchoSSHServer answers every exec request with "out:<cmd>" on stdout, "err:<cmd>" on
// stderr, the bytes read from stdin (if any) on stdout, and exit status 0.
func startEchoSSHServer(t *testing.T) (string, int) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { return nil, nil },
	}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveEchoSSH(conn, cfg)
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	return addr.IP.String(), addr.Port
}

func serveEchoSSH(conn net.Conn, cfg *ssh.ServerConfig) {
	_, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		ch, chReqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go func() {
			defer ch.Close()
			for req := range chReqs {
				if req.Type != "exec" {
					_ = req.Reply(false, nil)
					continue
				}
				_ = req.Reply(true, nil)
				cmd := string(req.Payload[4:])
				_, _ = io.WriteString(ch.Stderr(), "err:"+cmd)
				_, _ = io.WriteString(ch, "out:"+cmd)
				in, _ := io.ReadAll(ch)
				_, _ = ch.Write(in)
				status := make([]byte, 4)
				binary.BigEndian.PutUint32(status, 0)
				_, _ = ch.SendRequest("exit-status", false, status)
				return
			}
		}()
	}
}

// One buffer for stdout and stderr used to lose output or fill it with NUL bytes, because
// both copy goroutines called bytes.Buffer.ReadFrom at once.
func TestSSHRunKeepsAllOutputInSharedBuffer(t *testing.T) {
	host, port := startEchoSSHServer(t)
	sess, fp, err := sshDial(host, port, "root", "password", "pw", "")
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if !strings.HasPrefix(fp, "SHA256:") {
		t.Fatalf("fingerprint %q", fp)
	}
	for i := 0; i < 200; i++ {
		var buf bytes.Buffer
		if err := sess.Run(context.Background(), "echo hi", "payload", &buf); err != nil {
			t.Fatal(err)
		}
		got := buf.String()
		if strings.ContainsRune(got, 0) || len(got) != len("err:echo hi")+len("out:echo hi")+len("payload") ||
			!strings.Contains(got, "err:echo hi") || !strings.Contains(got, "out:echo hi") || !strings.Contains(got, "payload") {
			t.Fatalf("run %d: output %q", i, got)
		}
	}
}
