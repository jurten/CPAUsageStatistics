package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	methodHostHTTPDo   = "host.http.do"
	methodHostAuthList = "host.auth.list"
	methodHostAuthGet  = "host.auth.get"
)

type hostRPCClient interface {
	Call(method string, request any, response any) error
}

type nativeHostRPCClient struct{}

func (nativeHostRPCClient) Call(method string, request any, response any) error {
	rawRequest, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("序列化 CPA host 请求失败: %w", err)
	}
	rawResponse, callErr := callNativeHost(method, rawRequest)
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
