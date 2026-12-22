package upload

import (
	"context"
	"log/slog"
	"time"
)

// Pusher uploads the chosen devices' configs in turn, one per call of Send.
type Pusher struct {
	Protocol string
	Uploader Uploader
	Devices  []*Device
	Namer    *Namer
	Metrics  *Metrics // optional
	Log      *slog.Logger
	Ctx      context.Context

	next  int
	seq   int64
	Bytes int64 // bytes of successful uploads
}

// Send uploads n files, moving round the devices, and says how many worked
// (pace.SendFunc).
func (p *Pusher) Send(n int) (ok, failed int) {
	for range n {
		d := p.Devices[p.next]
		p.next = (p.next + 1) % len(p.Devices)
		p.seq++
		if p.upload(d) {
			ok++
		} else {
			failed++
		}
	}
	return ok, failed
}

func (p *Pusher) upload(d *Device) bool {
	start := time.Now()
	name, err := p.Namer.Name(d, p.seq, start)
	data := d.Content()
	if err == nil {
		err = p.Uploader.Put(p.Ctx, name, data)
	}
	if p.Metrics != nil {
		p.Metrics.Observe(p.Protocol, len(data), time.Since(start), err)
	}
	if err != nil {
		p.Log.Warn("upload failed", "protocol", p.Protocol, "file", name, "hostname", d.Hostname, "err", err.Error())
		return false
	}
	p.Bytes += int64(len(data))
	p.Log.Debug("uploaded", "protocol", p.Protocol, "file", name, "bytes", len(data))
	return true
}
