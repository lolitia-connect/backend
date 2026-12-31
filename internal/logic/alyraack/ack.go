// Package alyraack records the last applied (not merely requested) policy per listener.
package alyraack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

func key(serverID int64, protocol, id string) string {
	return fmt.Sprintf("alyra:applied:%d:%s:%s", serverID, protocol, id)
}

type appliedPolicy struct {
	Revision string            `json:"revision"`
	Services map[string]string `json:"services"`
}

func Record(ctx context.Context, client *redis.Client, serverID int64, protocol, id string, services map[string]string, revision string) error {
	if client == nil {
		return errors.New("alyra: status store unavailable")
	}
	for svc, node := range services {
		if len(svc) == 0 || len(svc) > 128 || node == "" || len(node) > 32 {
			return errors.New("alyra: invalid service acknowledgement")
		}
	}
	if services == nil {
		services = map[string]string{}
	}
	policy := appliedPolicy{Services: services, Revision: revision}
	if len(policy.Revision) > 128 {
		return errors.New("alyra: invalid acknowledgement revision")
	}
	data, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	return client.Set(ctx, key(serverID, protocol, id), data, 3*time.Minute).Err()
}

func Forget(ctx context.Context, client *redis.Client, serverID int64, protocol, id string) {
	if client != nil {
		client.Del(ctx, key(serverID, protocol, id))
	}
}

func Usable(ctx context.Context, client *redis.Client, serverID int64, protocol, id string) bool {
	return client != nil && client.Exists(ctx, key(serverID, protocol, id)).Val() == 1
}

func Applied(ctx context.Context, client *redis.Client, serverID int64, protocol, id, svcID, expectedNode, revision string) bool {
	if client == nil || svcID == "" || revision == "" {
		return false
	}
	data, err := client.Get(ctx, key(serverID, protocol, id)).Bytes()
	var policy appliedPolicy
	if err != nil || json.Unmarshal(data, &policy) != nil || policy.Services == nil || policy.Revision != revision {
		return false
	}
	// Disabled nodes must be absent; enabled nodes must own this exact route.
	return policy.Services[svcID] == expectedNode
}
