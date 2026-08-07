package main

import (
	"fmt"
	"sync"
)

var globalRuntime = &pluginRuntime{activePluginID: pluginID}

type pluginRuntime struct {
	lifecycleMu    sync.Mutex
	mu             sync.RWMutex
	config         pluginConfig
	store          *usageStore
	prices         *priceManager
	activePluginID string
}

func (r *pluginRuntime) configure(raw []byte) error {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()
	cfg, err := parseConfig(raw)
	if err != nil {
		return err
	}
	r.mu.RLock()
	oldStore := r.store
	oldPrices := r.prices
	r.mu.RUnlock()
	newStore := oldStore
	if newStore == nil || newStore.path != cfg.DataFile {
		newStore, err = openUsageStore(cfg)
		if err != nil {
			return err
		}
	}
	newPrices, err := newPriceManager(cfg)
	if err != nil {
		if newStore != oldStore {
			newStore.close()
		}
		return fmt.Errorf("初始化价格目录失败: %w", err)
	}
	r.mu.Lock()
	r.config = cfg
	r.store = newStore
	r.prices = newPrices
	r.mu.Unlock()
	if oldStore != nil && oldStore != newStore {
		oldStore.close()
	}
	if oldPrices != nil {
		oldPrices.close()
	}
	return nil
}

func (r *pluginRuntime) handleUsage(record usageRecord) {
	r.mu.RLock()
	store := r.store
	includeNonGeneration := r.config.IncludeNonGeneration
	r.mu.RUnlock()
	if store == nil || (!record.Generate && !includeNonGeneration) {
		return
	}
	store.enqueue(eventFromUsage(record))
}

func (r *pluginRuntime) snapshot() (pluginConfig, *usageStore, *priceManager) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.config, r.store, r.prices
}

func (r *pluginRuntime) shutdown() {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()
	r.mu.Lock()
	store := r.store
	prices := r.prices
	r.store = nil
	r.prices = nil
	r.mu.Unlock()
	if store != nil {
		store.close()
	}
	if prices != nil {
		prices.close()
	}
}
