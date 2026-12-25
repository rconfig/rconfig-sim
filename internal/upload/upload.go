// Package upload pushes files to a receiver over FTP, SFTP or TFTP, the way network
// devices push their configs. Every upload opens its own connection, logs in where
// the protocol has a login, writes one file and closes.
package upload

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"
)

// Protocols are the supported protocols, in the order the docs list them.
var Protocols = []string{"ftp", "sftp", "tftp"}

// Uploader writes one file to the receiver.
type Uploader interface {
	Put(ctx context.Context, name string, data []byte) error
}

// Config is what an Uploader needs. User and Pass come from the environment and are
// never logged or put in an error.
type Config struct {
	Protocol   string
	Target     string // host:port
	RemoteDir  string // FTP and SFTP; empty = the login directory
	User, Pass string // FTP and SFTP
	KnownHosts string // SFTP: OpenSSH known_hosts file, required
	Timeout    time.Duration
}

// NeedsLogin reports whether the protocol takes a user name and password.
func NeedsLogin(protocol string) bool { return protocol == "ftp" || protocol == "sftp" }

// New checks c and returns the protocol's Uploader.
func New(c Config) (Uploader, error) {
	host, port, err := net.SplitHostPort(c.Target)
	if err != nil || host == "" {
		return nil, fmt.Errorf("--target %q: must be host:port", c.Target)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return nil, fmt.Errorf("--target %q: port must be from 1 to 65535", c.Target)
	}
	if c.Timeout <= 0 {
		return nil, errors.New("--timeout must be above 0")
	}
	if NeedsLogin(c.Protocol) && (c.User == "" || c.Pass == "") {
		return nil, errors.New("user name and password are required")
	}
	switch c.Protocol {
	case "ftp":
		return &ftpUploader{target: c.Target, dir: c.RemoteDir, user: c.User, pass: c.Pass, timeout: c.Timeout}, nil
	case "sftp":
		return newSFTP(c)
	case "tftp":
		if c.RemoteDir != "" {
			return nil, errors.New("--remote-dir does not apply to tftp: the server decides where files go")
		}
		return &tftpUploader{target: c.Target, timeout: c.Timeout / 5, tries: 5}, nil
	}
	return nil, fmt.Errorf("--protocol %q: must be ftp, sftp or tftp", c.Protocol)
}
