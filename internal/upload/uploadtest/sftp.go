package uploadtest

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// SFTP is an SSH server on 127.0.0.1 that offers only the sftp subsystem, rooted
// in a directory.
type SFTP struct {
	Addr string
	// KnownHostsLine is the known_hosts line for this server's host key.
	KnownHostsLine string
	ln             net.Listener
}

// StartSFTP serves root to user with password pass.
func StartSFTP(root, user, pass string) (*SFTP, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return nil, err
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(m ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
			if m.User() == user && string(p) == pass {
				return nil, nil
			}
			return nil, ssh.ErrNoAuth
		},
	}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &SFTP{
		Addr:           ln.Addr().String(),
		KnownHostsLine: knownhosts.Line([]string{knownhosts.Normalize(ln.Addr().String())}, signer.PublicKey()),
		ln:             ln,
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSFTP(c, cfg, root)
		}
	}()
	return s, nil
}

// OtherKnownHostsLine is a known_hosts line for this address with a different key,
// as if the server's key had changed.
func (s *SFTP) OtherKnownHostsLine() (string, error) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", err
	}
	return knownhosts.Line([]string{knownhosts.Normalize(s.Addr)}, k), nil
}

// Close stops accepting connections.
func (s *SFTP) Close() error { return s.ln.Close() }

func serveSFTP(c net.Conn, cfg *ssh.ServerConfig, root string) {
	defer c.Close()
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "session only")
			continue
		}
		ch, in, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			defer ch.Close()
			for req := range in {
				ok := req.Type == "subsystem" && len(req.Payload) > 4 && string(req.Payload[4:]) == "sftp"
				_ = req.Reply(ok, nil)
				if !ok {
					continue
				}
				srv, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(root))
				if err != nil {
					return
				}
				_ = srv.Serve()
				return
			}
		}()
	}
}
