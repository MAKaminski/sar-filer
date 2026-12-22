// Package ack runs the receipt poller: every 15 minutes, for every bank with
// a server-to-server transport, fetch new acknowledgments and apply them.
package ack

import (
	"context"
	"log/slog"
	"time"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/api"
)

type Poller struct {
	Svc      *api.Service
	Interval time.Duration
	Log      *slog.Logger
}

// Run blocks until ctx is done. The first pass runs at once.
func (p *Poller) Run(ctx context.Context) {
	if p.Interval <= 0 {
		p.Interval = 15 * time.Minute
	}
	t := time.NewTicker(p.Interval)
	defer t.Stop()
	for {
		p.Once(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Once polls every eligible bank one time.
func (p *Poller) Once(ctx context.Context) {
	banks, err := p.Svc.Store.ListBanks(ctx)
	if err != nil {
		p.Log.Error("poller: list banks", "err", err)
		return
	}
	for _, b := range banks {
		if b.Config.Transport.Mode == "manual_upload" || b.Config.Transport.Mode == "" {
			continue
		}
		acks, err := p.Svc.PollAcks(ctx, b.ID)
		if err != nil {
			p.Log.Warn("poller", "bank", b.LegalName, "err", err)
			continue
		}
		if len(acks) > 0 {
			p.Log.Info("poller", "bank", b.LegalName, "acks", len(acks))
		}
	}
}
