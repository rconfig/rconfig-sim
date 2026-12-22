package upload

import (
	"bytes"
	"context"
	"net"
	"path"
	"time"

	"github.com/jlaffaye/ftp"
)

// ftpUploader stores files with plain FTP in passive mode (EPSV when the server
// offers it, otherwise PASV).
type ftpUploader struct {
	target, dir, user, pass string
	timeout                 time.Duration
}

func (u *ftpUploader) Put(ctx context.Context, name string, data []byte) error {
	deadline := time.Now().Add(u.timeout)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	// One deadline for the control and every data connection, so a stalled server
	// cannot hold an upload past the timeout.
	dial := func(network, address string) (net.Conn, error) {
		var d net.Dialer
		conn, err := d.DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return conn, conn.SetDeadline(deadline)
	}
	c, err := ftp.Dial(u.target, ftp.DialWithDialFunc(dial))
	if err != nil {
		return err
	}
	defer c.Quit()
	if err := c.Login(u.user, u.pass); err != nil {
		return err
	}
	return c.Stor(remotePath(u.dir, name), bytes.NewReader(data))
}

func remotePath(dir, name string) string {
	if dir == "" {
		return name
	}
	return path.Join(dir, name)
}
