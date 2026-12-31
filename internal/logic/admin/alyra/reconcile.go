package alyra

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/perfect-panel/server/ent"
	remote "github.com/perfect-panel/server/pkg/alyra"
	"go.uber.org/zap"
)

var pendingJobs sync.Map

// The persisted row is the source of truth. Coalesce retries for one pause,
// stop on any superseding edit, and leave a manual sync path after a restart.
func (l *Logic) resumePending(b *ent.AlyraBinding, expected remote.Service) {
	key := struct {
		db               *ent.Client
		id               int64
		updated          int64
		forward, session string
		enabled          bool
	}{l.svc.Store.Ent(), b.ID, b.UpdatedAt.UnixNano(), b.ForwardID, b.SessionID, b.VerifySvcID}
	if _, loaded := pendingJobs.LoadOrStore(key, struct{}{}); loaded {
		return
	}
	service := l.svc
	go func() {
		defer pendingJobs.Delete(key)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		manager := NewLogic(ctx, service)
		if err := manager.followPause(b, &expected); err != nil {
			zap.S().Warnw("Alyra service ID transition pending; retry synchronization", "node_id", b.NodeID, "error", err)
		}
	}()
}

func (l *Logic) followPause(b *ent.AlyraBinding, expected *remote.Service) error {
	delay := 250 * time.Millisecond
	for {
		select {
		case <-l.ctx.Done():
			return l.ctx.Err()
		case <-time.After(delay):
		}
		delay = min(delay*2, 3*time.Second)
		active, err := l.svc.Store.Ent().AlyraBinding.Query().Where(bindingSnapshot(b)...).Exist(l.ctx)
		if err != nil || !active {
			return err
		}
		n, err := l.svc.Store.Node().FindOneNode(l.ctx, b.NodeID)
		if err != nil {
			return err
		}
		config, client, err := l.client()
		if err != nil {
			return err
		}
		if config.APIURL != b.APIURL {
			return inputError("the node is bound to another Alyra API address")
		}
		if b.VerifySvcID {
			if err := l.checkInbound(n, expected.Protocol, expected.TargetPort); err != nil {
				return err
			}
		}
		err = l.reconcile(client, n, b, expected, false)
		if !errors.Is(err, errPending) {
			return err
		}
	}
}
