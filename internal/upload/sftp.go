package upload

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// sftpUploader writes files over SFTP. The server's host key must be in the
// known_hosts file; there is no way to skip the check.
type sftpUploader struct {
	target, dir string
	timeout     time.Duration
	config      *ssh.ClientConfig
}

func newSFTP(c Config) (*sftpUploader, error) {
	if c.KnownHosts == "" {
		return nil, errors.New("--known-hosts is required for sftp: the server's host key is always checked")
	}
	check, err := knownhosts.New(c.KnownHosts)
	if err != nil {
		return nil, fmt.Errorf("--known-hosts: %w", err)
	}
	return &sftpUploader{
		target:  c.Target,
		dir:     c.RemoteDir,
		timeout: c.Timeout,
		config: &ssh.ClientConfig{
			User:            c.User,
			Auth:            []ssh.AuthMethod{ssh.Password(c.Pass)},
			HostKeyCallback: check,
			Timeout:         c.Timeout,
		},
	}, nil
}

func (u *sftpUploader) Put(ctx context.Context, name string, data []byte) error {
	deadline := time.Now().Add(u.timeout)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", u.target)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	sc, chans, reqs, err := ssh.NewClientConn(conn, u.target, u.config)
	if err != nil {
		return err
	}
	client := ssh.NewClient(sc, chans, reqs)
	defer client.Close()
	s, err := sftp.NewClient(client)
	if err != nil {
		return err
	}
	defer s.Close()
	f, err := s.Create(remotePath(u.dir, name))
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
