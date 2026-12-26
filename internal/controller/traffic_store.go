// traffic_store.go is the etcd side of the traffic documents. Mirrored by
// memstore_test.go.

package controller

import (
	"context"
	"fmt"
)

func (s *EtcdStore) PutTraffic(ctx context.Context, name string, document []byte) error {
	if _, err := s.client.Put(ctx, TrafficKey(name), string(document)); err != nil {
		return fmt.Errorf("etcd put traffic %s: %w", name, err)
	}

	return nil
}

func (s *EtcdStore) GetTraffic(ctx context.Context, name string) ([]byte, error) {
	resp, err := s.client.Get(ctx, TrafficKey(name))
	if err != nil {
		return nil, fmt.Errorf("etcd get traffic %s: %w", name, err)
	}

	if len(resp.Kvs) == 0 {
		return nil, nil
	}

	return resp.Kvs[0].Value, nil
}
