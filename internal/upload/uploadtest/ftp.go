// Package uploadtest has small FTP, SFTP and TFTP receivers on 127.0.0.1 for tests.
// They store what they receive in a directory and are not for any other use.
package uploadtest

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// FTP is a minimal passive-mode FTP receiver: USER, PASS, FEAT, TYPE, OPTS, EPSV,
// PASV, STOR and QUIT.
type FTP struct {
	Addr string
	ln   net.Listener
}

// StartFTP stores uploads under root. With epsv, FEAT offers EPSV; otherwise the
// client has to fall back to PASV.
func StartFTP(root, user, pass string, epsv bool) (*FTP, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &FTP{Addr: ln.Addr().String(), ln: ln}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveFTP(c, root, user, pass, epsv)
		}
	}()
	return s, nil
}

// Close stops accepting connections.
func (s *FTP) Close() error { return s.ln.Close() }

func serveFTP(c net.Conn, root, user, pass string, epsv bool) {
	defer c.Close()
	r := bufio.NewReader(c)
	say := func(format string, a ...any) { fmt.Fprintf(c, format+"\r\n", a...) }
	say("220 ready")
	var gotUser string
	loggedIn := false
	var data net.Listener
	defer func() {
		if data != nil {
			data.Close()
		}
	}()
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd, arg, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
		switch strings.ToUpper(cmd) {
		case "USER":
			gotUser = arg
			say("331 password please")
		case "PASS":
			if gotUser == user && arg == pass {
				loggedIn = true
				say("230 logged in")
			} else {
				say("530 login incorrect")
			}
		case "FEAT":
			if epsv {
				say("211-Features:\r\n EPSV\r\n211 End")
			} else {
				say("211-Features:\r\n MDTM\r\n211 End")
			}
		case "TYPE", "OPTS":
			say("200 ok")
		case "EPSV", "PASV":
			if !loggedIn {
				say("530 not logged in")
				continue
			}
			if data != nil {
				data.Close()
			}
			if data, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
				say("425 no data port")
				continue
			}
			port := data.Addr().(*net.TCPAddr).Port
			if strings.EqualFold(cmd, "EPSV") {
				say("229 Entering Extended Passive Mode (|||%d|)", port)
			} else {
				say("227 Entering Passive Mode (127,0,0,1,%d,%d)", port/256, port%256)
			}
		case "STOR":
			if !loggedIn || data == nil {
				say("425 use PASV first")
				continue
			}
			say("150 ok, send it")
			dc, err := data.Accept()
			if err != nil {
				say("425 no data connection")
				continue
			}
			body, _ := io.ReadAll(dc)
			dc.Close()
			data.Close()
			data = nil
			if err := os.WriteFile(safeJoin(root, arg), body, 0o644); err != nil {
				say("553 cannot store")
				continue
			}
			say("226 stored")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("502 not implemented")
		}
	}
}

// safeJoin keeps name inside root.
func safeJoin(root, name string) string {
	return filepath.Join(root, filepath.Clean("/"+name))
}
