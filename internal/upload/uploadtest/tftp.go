package uploadtest

import (
	"bytes"
	"encoding/binary"
	"net"
	"os"
	"sync/atomic"
	"time"
)

// TFTPOptions make the TFTP receiver misbehave the way real networks do.
type TFTPOptions struct {
	// DropFirstAck drops the ACK of block 1 of the first transfer once, so the
	// client has to send that block again.
	DropFirstAck bool
	// Stray sends an ERROR from another port before each data ACK; the client must
	// ignore it.
	Stray bool
}

// TFTP accepts write requests on 127.0.0.1 and answers each from a new port.
type TFTP struct {
	Addr    string
	conn    *net.UDPConn
	dropped atomic.Bool
}

// StartTFTP stores uploads under root.
func StartTFTP(root string, opt TFTPOptions) (*TFTP, error) {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, err
	}
	s := &TFTP{Addr: conn.LocalAddr().String(), conn: conn}
	go func() {
		buf := make([]byte, 1024)
		for {
			n, client, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if n < 4 || binary.BigEndian.Uint16(buf) != 2 {
				continue
			}
			parts := bytes.Split(buf[2:n], []byte{0})
			go s.receive(client, safeJoin(root, string(parts[0])), opt)
		}
	}()
	return s, nil
}

// Close stops accepting requests.
func (s *TFTP) Close() error { return s.conn.Close() }

func ack(block uint16) []byte {
	return []byte{0, 4, byte(block >> 8), byte(block)}
}

func (s *TFTP) receive(client *net.UDPAddr, path string, opt TFTPOptions) {
	tid, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return
	}
	defer tid.Close()
	send := func(block uint16) {
		if opt.Stray && block > 0 {
			// An ERROR from another port: a client that does not check the port fails.
			if other, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}); err == nil {
				_, _ = other.WriteToUDP([]byte("\x00\x05\x00\x00stray\x00"), client)
				other.Close()
			}
		}
		_, _ = tid.WriteToUDP(ack(block), client)
	}
	send(0)
	var body []byte
	last := uint16(0)
	buf := make([]byte, 4+512)
	for {
		_ = tid.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, from, err := tid.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if from.Port != client.Port || n < 4 || binary.BigEndian.Uint16(buf) != 3 {
			continue
		}
		block := binary.BigEndian.Uint16(buf[2:])
		if block == last {
			send(last) // a resent block: ACK again
			continue
		}
		if block != last+1 {
			continue
		}
		body = append(body, buf[4:n]...)
		last = block
		done := n-4 < 512
		if done {
			// Stored before the last ACK, so the file is there when the client returns.
			_ = os.WriteFile(path, body, 0o644)
		}
		if block == 1 && opt.DropFirstAck && s.dropped.CompareAndSwap(false, true) {
			continue // lost ACK: the client sends block 1 again and gets it then
		}
		send(block)
		if done {
			// Stay a little to answer a resent last block.
			_ = tid.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			for {
				if _, _, err := tid.ReadFromUDP(buf); err != nil {
					return
				}
				send(block)
			}
		}
	}
}
