package group

import (
	"time"

	"github.com/perfect-panel/server/internal/model/user"
)

// NodeGroup 节点组模型
type NodeGroup struct {
	Id                  int64
	Name                string
	Type                string
	Description         string
	Sort                int
	ForCalculation      *bool
	IsExpiredGroup      *bool
	ExpiredDaysLimit    int
	MaxTrafficGBExpired *int64
	SpeedLimit          int // KiB/s, as configured in the admin panel.
	MinTrafficGB        *int64
	MaxTrafficGB        *int64
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

func (g *NodeGroup) GraceCutoff(now time.Time) time.Time {
	return now.UTC().AddDate(0, 0, -max(0, g.ExpiredDaysLimit))
}

func (g *NodeGroup) AllowsGraceAccess(expiresAt time.Time, upload, download int64, now time.Time) bool {
	return user.HasSubscriptionExpired(expiresAt, now) && expiresAt.After(g.GraceCutoff(now)) &&
		!g.GraceTrafficExhausted(upload, download)
}

func (g *NodeGroup) GraceTrafficExhausted(upload, download int64) bool {
	if g.MaxTrafficGBExpired == nil || *g.MaxTrafficGBExpired <= 0 {
		return false
	}
	usedGiB := (uint64(max(0, upload)) + uint64(max(0, download))) / (1 << 30)
	return usedGiB >= uint64(*g.MaxTrafficGBExpired)
}
