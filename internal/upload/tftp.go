package upload

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"time"
)

// TFTP opcodes (RFC 1350).
const (
	opWRQ   = 2
	opDATA  = 3
	opACK   = 4
	opERROR = 5

	tftpBlock = 512
)

// tftpUploader writes files with a TFTP write request in octet mode. The server
// answers from a new port for each transfer (its transfer ID); the rest of the
// transfer goes to that port and packets from any other port are ignored.
type tftpUploader struct {
	target  string
	timeout time.Duration // per packet, before a retransmit
	tries   int
}

func (u *tftpUploader) Put(ctx context.Context, name string, data []byte) error {
	raddr, err := net.ResolveUDPAddr("udp", u.target)
	if err != nil {
		return err
	}
	conn, err := net.ListenUDP("udp", nil)
	if err != nil {
		return err
	}
	defer conn.Close()

	wrq := append([]byte{0, opWRQ}, name...)
	wrq = append(wrq, 0)
	wrq = append(wrq, "octet"...)
	wrq = append(wrq, 0)

	// The write request is answered by ACK 0 from the server's transfer port.
	tid, err := u.exchange(ctx, conn, raddr, wrq, 0, nil)
	if err != nil {
		return fmt.Errorf("write request: %w", err)
	}
	block := uint16(0)
	for off := 0; ; off += tftpBlock {
		end := min(off+tftpBlock, len(data))
		block++ // wraps after 65535, as servers expect
		pkt := make([]byte, 4, 4+end-off)
		binary.BigEndian.PutUint16(pkt[0:], opDATA)
		binary.BigEndian.PutUint16(pkt[2:], block)
		pkt = append(pkt, data[off:end]...)
		if _, err := u.exchange(ctx, conn, tid, pkt, block, tid); err != nil {
			return fmt.Errorf("block %d: %w", block, err)
		}
		// A block shorter than 512 bytes ends the transfer; a file of a whole number
		// of blocks ends with an empty one.
		if end-off < tftpBlock {
			return nil
		}
	}
}

// exchange sends pkt to dst and waits for the ACK of block, sending again on each
// timeout. With from set, only packets from that address count; otherwise the
// first answer from the target's IP sets the address. It returns the address the
// ACK came from.
func (u *tftpUploader) exchange(ctx context.Context, conn *net.UDPConn, dst *net.UDPAddr, pkt []byte, block uint16, from *net.UDPAddr) (*net.UDPAddr, error) {
	buf := make([]byte, 4+tftpBlock)
	for try := 0; try < u.tries; try++ {
		if _, err := conn.WriteToUDP(pkt, dst); err != nil {
			return nil, err
		}
		wait := time.Now().Add(u.timeout)
		if d, ok := ctx.Deadline(); ok && d.Before(wait) {
			wait = d
		}
		if err := conn.SetReadDeadline(wait); err != nil {
			return nil, err
		}
		for {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			n, addr, err := conn.ReadFromUDP(buf)
			if err != nil {
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() {
					break // send again
				}
				return nil, err
			}
			if from != nil && !sameAddr(addr, from) {
				continue // another transfer's packet
			}
			if from == nil && !addr.IP.Equal(dst.IP) {
				continue
			}
			if n < 4 {
				continue
			}
			switch binary.BigEndian.Uint16(buf[0:]) {
			case opERROR:
				msg := bytes.TrimRight(buf[4:n], "\x00")
				return nil, fmt.Errorf("server error %d: %s", binary.BigEndian.Uint16(buf[2:]), msg)
			case opACK:
				if binary.BigEndian.Uint16(buf[2:]) == block {
					return addr, nil
				}
				// An ACK for an earlier block: ignore it rather than resend, so
				// duplicates never multiply.
			}
		}
	}
	return nil, fmt.Errorf("no answer after %d tries", u.tries)
}

func sameAddr(a, b *net.UDPAddr) bool { return a.Port == b.Port && a.IP.Equal(b.IP) }
