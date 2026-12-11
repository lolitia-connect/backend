package auth

import (
	"context"
	"fmt"
	"time"

	"github.com/perfect-panel/server/internal/config"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/logging"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

func registerIpLimit(svcCtx *svc.ServiceContext, ctx context.Context, registerIp, authType, account string) (isOk bool) {
	if !svcCtx.Config.Register.EnableIpRegisterLimit {
		return true
	}

	// Add timeout protection for Redis operations
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	// Use a sorted set to track IP registrations with timestamp as score
	// Key format: register:ip:{ip}
	key := fmt.Sprintf("%s%s", config.RegisterIpKeyPrefix, registerIp)
	now := time.Now().Unix()
	expiration := int64(svcCtx.Config.Register.IpRegisterLimitDuration) * 60

	// Clean up expired entries first (remove entries older than expiration duration)
	expireTimestamp := now - expiration
	removed, err := svcCtx.Redis.ZRemRangeByScore(ctx, key, "0", fmt.Sprintf("%d", expireTimestamp)).Result()
	if err != nil {
		zap.S().Warnw("register ip limit cleanup failed", logging.Err(err))
		return true
	}
	if removed > 0 {
		zap.S().Debugw("register ip limit entries expired", zap.Int64("removed_count", removed))
	}

	// Get current count of registrations within the time window
	count, err := svcCtx.Redis.ZCard(ctx, key).Result()
	if err != nil {
		zap.S().Warnw("register ip limit count failed", logging.Err(err))
		return true
	}

	// Check if limit is reached
	if count >= svcCtx.Config.Register.IpRegisterLimit {
		zap.S().Infow("register rejected",
			zap.String("reason", "ip register limit reached"),
			zap.Int64("current_count", count),
			zap.Int64("limit", svcCtx.Config.Register.IpRegisterLimit),
		)
		return false
	}

	// Add new registration entry with current timestamp as score
	member := fmt.Sprintf("%s:%s", authType, account)
	if err := svcCtx.Redis.ZAdd(ctx, key, redis.Z{
		Score:  float64(now),
		Member: member,
	}).Err(); err != nil {
		zap.S().Warnw("register ip limit recording failed", logging.Err(err))
		return true
	}

	// Set expiration on the sorted set key
	if err := svcCtx.Redis.Expire(ctx, key, time.Minute*time.Duration(svcCtx.Config.Register.IpRegisterLimitDuration)).Err(); err != nil {
		zap.S().Warnw("register ip limit expiry set failed", logging.Err(err))
	}

	return true
}
