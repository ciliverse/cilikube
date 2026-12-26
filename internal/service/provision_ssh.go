package service

import (
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// remoteSession runs commands on one host. Output is streamed to w as it arrives.
type remoteSession interface {
	Run(ctx context.Context, cmd, stdin string, w io.Writer) error
	Close() error
}

// splitSession keeps stdout and stderr apart, for output that is file content.
type splitSession interface {
	RunSplit(ctx context.Context, cmd, stdin string, stdout, stderr io.Writer) error
}

// dialFunc opens one SSH session. The string result is the observed SHA256 host key fingerprint.
type dialFunc func(address string, port int, user, authKind, secret, expectedFingerprint string) (remoteSession, string, error)

type sshRemote struct {
	client *ssh.Client
}

// Run streams stdout and stderr to w. Cancelling ctx kills the session and closes the
// connection; a remote process that ignores the hangup may still finish on the host.
func (s *sshRemote) Run(ctx context.Context, cmd, stdin string, w io.Writer) error {
	lw := &lockedWriter{w: w}
	return s.RunSplit(ctx, cmd, stdin, lw, lw)
}

// lockedWriter lets the stdout and stderr copy goroutines share one writer. It also hides
// io.ReaderFrom: with a shared bytes.Buffer, two concurrent ReadFrom calls grow and fill the
// same slice and the output comes back empty or full of NUL bytes.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func (s *sshRemote) RunSplit(ctx context.Context, cmd, stdin string, stdout, stderr io.Writer) error {
	return s.RunReader(ctx, cmd, strings.NewReader(stdin), stdout, stderr)
}

func (s *sshRemote) RunReader(ctx context.Context, cmd string, stdin io.Reader, stdout, stderr io.Writer) error {
	sess, err := s.client.NewSession()
	if err != nil {
		return err
	}
	defer sess.Close()
	sess.Stdout = stdout
	sess.Stderr = stderr
	sess.Stdin = stdin
	if err := sess.Start(cmd); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- sess.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		_ = sess.Signal(ssh.SIGKILL)
		_ = s.client.Close()
		<-done
		return ctx.Err()
	}
}

func (s *sshRemote) Close() error { return s.client.Close() }

func sshDial(address string, port int, user, authKind, secret, expectedFingerprint string) (remoteSession, string, error) {
	auth, err := sshAuth(authKind, secret)
	if err != nil {
		return nil, "", err
	}
	var observed string
	var keyErr error
	cfg := &ssh.ClientConfig{
		User: user,
		Auth: []ssh.AuthMethod{auth},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			fp, err := checkHostKey(expectedFingerprint, key)
			observed = fp
			keyErr = err
			return err
		},
		Timeout: 20 * time.Second,
	}
	client, err := ssh.Dial("tcp", net.JoinHostPort(address, strconv.Itoa(port)), cfg)
	if err != nil {
		if keyErr != nil {
			return nil, observed, keyErr
		}
		return nil, observed, err
	}
	go keepAlive(client)
	return &sshRemote{client: client}, observed, nil
}

// checkHostKey accepts a new key when expected is empty (trust on first use).
// A stored fingerprint must match; both values are included in a mismatch error.
func checkHostKey(expected string, key ssh.PublicKey) (string, error) {
	if key == nil {
		return "", fmt.Errorf("host key is missing")
	}
	fp := ssh.FingerprintSHA256(key)
	expected = strings.TrimSpace(expected)
	if expected == "" || expected == fp {
		return fp, nil
	}
	return fp, fmt.Errorf("host key mismatch: expected %s, got %s", expected, fp)
}

// keepAlive stops NAT and firewalls from dropping the connection during long apt runs.
func keepAlive(client *ssh.Client) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for range t.C {
		if _, _, err := client.SendRequest("keepalive@openssh.com", true, nil); err != nil {
			return
		}
	}
}

func sshAuth(authKind, secret string) (ssh.AuthMethod, error) {
	switch authKind {
	case "key":
		signer, err := ssh.ParsePrivateKey([]byte(secret))
		if err != nil {
			return nil, fmt.Errorf("private key: %w", err)
		}
		return ssh.PublicKeys(signer), nil
	case "password":
		if secret == "" {
			return nil, fmt.Errorf("password is empty")
		}
		return ssh.Password(secret), nil
	default:
		return nil, fmt.Errorf("auth kind must be password or key")
	}
}

// scriptMarker separates the sudo password from the script on stdin.
const scriptMarker = "__CILIKUBE_SCRIPT_7f3a__"

// scriptBootstrap drops stdin up to the marker, then runs the rest of stdin as the script.
// Scripts can be far larger than one exec argument (embedded manifests), so they never go
// on the command line. A sudo that skips the prompt leaves the password unread, and the loop
// discards it instead of running it. The script itself gets /dev/null as stdin.
var scriptBootstrap = shellQuote(`while IFS= read -r l; do [ "$l" = "` + scriptMarker + `" ] && break; done; exec bash /dev/fd/3 3<&0 </dev/null`)

// rootCommand returns a command and stdin that run a bash script as root. Non-root users go
// through sudo; password logins feed the password to sudo first, key logins need passwordless sudo.
func rootCommand(user, authKind, secret, script string) (cmd, stdin string) {
	body := scriptMarker + "\n" + script
	if user == "root" {
		return "bash -c " + scriptBootstrap, body
	}
	if authKind == "password" {
		return "sudo -S -p '' bash -c " + scriptBootstrap, secret + "\n" + body
	}
	return "sudo -n bash -c " + scriptBootstrap, body
}

// decodeRootScript recovers the script from a rootCommand stdin. Showcase and tests use it.
func decodeRootScript(stdin string) (string, bool) {
	_, script, ok := strings.Cut(stdin, scriptMarker+"\n")
	return script, ok
}
