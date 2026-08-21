package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

const (
	methodHostHTTPDo   = "host.http.do"
	methodHostAuthList = "host.auth.list"
	methodHostAuthGet  = "host.auth.get"
)

type hostRPCClient interface {
	Call(method string, request any, response any) error
}

var (
	hostCallerMu sync.RWMutex
	hostCaller   func(string, []byte) ([]byte, error)
)

// SetHostCaller supplies the CPA host callback used by quota monitoring.
func SetHostCaller(caller func(string, []byte) ([]byte, error)) {
	hostCallerMu.Lock()
	hostCaller = caller
	hostCallerMu.Unlock()
}

type nativeHostRPCClient struct{}

func (nativeHostRPCClient) Call(method string, request any, response any) error {
	rawRequest, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("序列化 CPA host 请求失败: %w", err)
	}
	hostCallerMu.RLock()
	caller := hostCaller
	hostCallerMu.RUnlock()
	if caller == nil {
		return errors.New("CPA host callback 不可用")
	}
	rawResponse, callErr := caller(method, rawRequest)
	if callErr != nil && len(rawResponse) == 0 {
		return callErr
	}
	var result envelope
	if err = json.Unmarshal(rawResponse, &result); err != nil {
		if callErr != nil {
			return callErr
		}
		return fmt.Errorf("解析 CPA host 响应失败: %w", err)
	}
	if !result.OK {
		if result.Error != nil && strings.TrimSpace(result.Error.Message) != "" {
			return fmt.Errorf("CPA host callback %s: %s", method, result.Error.Message)
		}
		return fmt.Errorf("CPA host callback %s 失败", method)
	}
	if response == nil || len(result.Result) == 0 {
		return nil
	}
	if err = json.Unmarshal(result.Result, response); err != nil {
		return fmt.Errorf("解析 CPA host callback %s 结果失败: %w", method, err)
	}
	return nil
}
